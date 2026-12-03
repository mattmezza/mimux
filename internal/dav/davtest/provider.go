// SPDX-License-Identifier: AGPL-3.0-only
// Package davtest provides a loopback DAV write fixture for workspace tests.
package davtest

import (
	"database/sql"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

func Calendar(t *testing.T, db *sql.DB, id int64) {
	t.Helper()
	_, err := db.Exec(`INSERT INTO calendar_sources (id,name,kind,endpoint,collection,writable)
		VALUES (?,'Test calendar','caldav',?,'/calendar/',1)
		ON CONFLICT(id) DO UPDATE SET kind=excluded.kind, endpoint=excluded.endpoint, collection=excluded.collection, writable=1`,
		id, provider(t))
	if err != nil {
		t.Fatal(err)
	}
}

func AddressBook(t *testing.T, db *sql.DB, id int64) {
	t.Helper()
	result, err := db.Exec("INSERT INTO contact_connections (name,url) VALUES ('Test CardDAV',?)", provider(t))
	if err != nil {
		t.Fatal(err)
	}
	conn, err := result.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`INSERT INTO contact_books (id,name,kind,connection_id,remote_path)
		VALUES (?,'Test address book','carddav',?,'/contacts/')
		ON CONFLICT(id) DO UPDATE SET kind=excluded.kind, connection_id=excluded.connection_id, remote_path=excluded.remote_path, writable=1`,
		id, conn)
	if err != nil {
		t.Fatal(err)
	}
}

type resource struct{ data, etag string }

func provider(t *testing.T) string {
	t.Helper()
	var mu sync.Mutex
	var version int
	items := make(map[string]resource)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		item, exists := items[r.URL.Path]
		switch r.Method {
		case http.MethodPut:
			create := r.Header.Get("If-None-Match") == "*"
			if create == exists || exists && r.Header.Get("If-Match") != item.etag {
				w.WriteHeader(http.StatusPreconditionFailed)
				return
			}
			data, err := io.ReadAll(r.Body)
			if err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			version++
			etag := fmt.Sprintf("%q", fmt.Sprint(version))
			items[r.URL.Path] = resource{string(data), etag}
			w.Header().Set("ETag", etag)
			if create {
				w.WriteHeader(http.StatusCreated)
			} else {
				w.WriteHeader(http.StatusNoContent)
			}
		case http.MethodGet:
			if !exists {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("ETag", item.etag)
			_, _ = io.WriteString(w, item.data)
		case http.MethodDelete:
			if !exists || r.Header.Get("If-Match") != item.etag {
				w.WriteHeader(http.StatusPreconditionFailed)
				return
			}
			delete(items, r.URL.Path)
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	t.Cleanup(server.Close)
	return server.URL
}
