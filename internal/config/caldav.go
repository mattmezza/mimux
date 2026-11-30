// SPDX-License-Identifier: AGPL-3.0-only
package config

import "strings"

// CalDAVEndpoint returns the provider's CalDAV discovery URL when the account
// has a password that can be tried there. Match both configured mail hosts so
// custom domains work without inferring a provider from the email address.
func (a Account) CalDAVEndpoint() string {
	switch domain := a.mailDAVDomain(); domain {
	case "purelymail.com":
		return "https://purelymail.com/"
	case "fastmail.com":
		return "https://caldav.fastmail.com/"
	case "":
		return ""
	default:
		return "https://calendar." + domain + "/"
	}
}

// CardDAVEndpoint returns the provider's CardDAV discovery URL when the Mail
// account's password can be tried there.
func (a Account) CardDAVEndpoint() string {
	switch domain := a.mailDAVDomain(); domain {
	case "purelymail.com":
		return "https://purelymail.com/"
	case "fastmail.com":
		return "https://carddav.fastmail.com/"
	case "":
		return ""
	default:
		return "https://contacts." + domain + "/carddav"
	}
}

func (a Account) mailDAVDomain() string {
	if a.Auth != "password" || a.Password == "" || strings.TrimSpace(a.Email) == "" {
		return ""
	}
	imap := strings.ToLower(strings.TrimSuffix(a.IMAPHost, "."))
	smtp := strings.ToLower(strings.TrimSuffix(a.SMTPHost, "."))
	switch {
	case imap == "imap.purelymail.com" && smtp == "smtp.purelymail.com":
		return "purelymail.com"
	case imap == "imap.fastmail.com" && smtp == "smtp.fastmail.com":
		return "fastmail.com"
	}
	for _, domain := range []string{"zoho.com", "zoho.eu", "zoho.in", "zoho.com.au", "zoho.com.cn", "zoho.jp"} {
		if (imap == "imap."+domain || imap == "imappro."+domain) &&
			(smtp == "smtp."+domain || smtp == "smtppro."+domain) {
			return domain
		}
	}
	return ""
}
