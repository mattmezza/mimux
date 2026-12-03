// SPDX-License-Identifier: AGPL-3.0-only

// Package dav provides the outbound transport for user-configured calendar and
// address book sources.
package dav

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const maxResponseSize = 16 << 20

var ErrUnauthorized = errors.New("the server rejected the authorization")

type Client struct {
	endpoint *url.URL
	username string
	password string
	bearer   func(context.Context) (string, error)
	http     *http.Client
}

func NewClient(rawURL, username, password string) (*Client, error) {
	endpoint, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || endpoint.Hostname() == "" || endpoint.User != nil || endpoint.Fragment != "" || endpoint.Opaque != "" {
		return nil, errors.New("enter a valid server URL without credentials or a fragment")
	}
	host := endpoint.Hostname()
	loopback := strings.EqualFold(host, "localhost") || net.ParseIP(host).IsLoopback()
	if endpoint.Scheme != "https" && (endpoint.Scheme != "http" || !loopback) {
		return nil, errors.New("use an HTTPS server URL")
	}
	c := &Client{endpoint: endpoint, username: username, password: password}
	c.http = &http.Client{
		Timeout: 25 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 || !c.sameOrigin(req.URL) {
				return errors.New("calendar or address book server redirected to another origin or too many times")
			}
			// DAV service discovery redirects its PROPFIND to the service
			// path. net/http changes the method to GET on 301/302/303.
			original := via[0]
			if original.Method == "PROPFIND" {
				req.Method = original.Method
				if req.Body == nil && original.GetBody != nil {
					body, err := original.GetBody()
					if err != nil {
						return err
					}
					req.Body, req.GetBody, req.ContentLength = body, original.GetBody, original.ContentLength
				}
			}
			return nil
		},
	}
	return c, nil
}

// NewBearerClient configures a token source for requests to a single HTTPS
// origin. Resolve and the redirect policy apply before any other origin is used.
func NewBearerClient(rawURL string, token func(context.Context) (string, error)) (*Client, error) {
	client, err := NewClient(rawURL, "", "")
	if err != nil {
		return nil, err
	}
	if client.endpoint.Scheme != "https" || token == nil {
		return nil, errors.New("use HTTPS for bearer authentication")
	}
	client.bearer = token
	return client, nil
}

func (c *Client) Endpoint() string { return c.endpoint.String() }

func (c *Client) sameOrigin(u *url.URL) bool {
	return u.User == nil && u.Scheme == c.endpoint.Scheme && strings.EqualFold(u.Host, c.endpoint.Host)
}

// Resolve joins a DAV resource href to the configured endpoint. Restricting the
// origin here also covers absolute hrefs supplied by a server in a REPORT.
func (c *Client) Resolve(path string) (string, error) {
	u, err := c.endpoint.Parse(path)
	if err != nil || !c.sameOrigin(u) || u.Fragment != "" {
		return "", errors.New("calendar or address book resource is outside its server")
	}
	return u.String(), nil
}

func (c *Client) Do(req *http.Request) (*http.Response, error) {
	return c.do(req, c.http)
}

// DoUnredirected keeps a provider mutation on the exact resource whose
// permissions were checked. It also preserves the response to a redirected POST.
func (c *Client) DoUnredirected(req *http.Request) (*http.Response, error) {
	client := *c.http
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return c.do(req, &client)
}

func (c *Client) do(req *http.Request, client *http.Client) (*http.Response, error) {
	if !c.sameOrigin(req.URL) {
		return nil, errors.New("calendar or address book request is outside its server")
	}
	request := req.Clone(req.Context())
	if c.bearer != nil {
		token, err := c.bearer(req.Context())
		if err != nil {
			return nil, err
		}
		request.Header.Set("Authorization", "Bearer "+token)
	} else if c.username != "" || c.password != "" {
		request.SetBasicAuth(c.username, c.password)
	}
	response, err := client.Do(request) // #nosec G704 -- authenticated user configured this destination and requests/redirects are restricted to its origin
	if err != nil {
		// net/http errors can include a private subscription URL or token.
		return nil, errors.New("could not reach the calendar or address book server")
	}
	if c.bearer != nil && response.StatusCode == http.StatusUnauthorized {
		_ = response.Body.Close()
		return nil, ErrUnauthorized
	}
	response.Body = http.MaxBytesReader(nil, response.Body, maxResponseSize)
	return response, nil
}
