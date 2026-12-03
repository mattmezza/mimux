// SPDX-License-Identifier: AGPL-3.0-only
package calendar

import (
	"context"
	"fmt"
	"net/http"
	"strings"
)

func calendarObjectURL(src source, href string) string {
	if strings.HasPrefix(href, "/") || strings.Contains(href, "://") {
		return href
	}
	return strings.TrimRight(src.collection, "/") + "/" + href
}

func putRemote(ctx context.Context, src source, href, etag, data string, creating bool) (string, string, error) {
	if src.Kind != "caldav" || !src.Writable {
		return "", "", ErrReadOnly
	}
	if !creating && etag == "" {
		return "", "", fmt.Errorf("%w: sync the calendar before writing", ErrConflict)
	}
	client, err := src.davClient()
	if err != nil {
		return "", "", err
	}
	href = calendarObjectURL(src, href)
	target, err := client.Resolve(href)
	if err != nil {
		return "", "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, target, strings.NewReader(data))
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Content-Type", "text/calendar; charset=utf-8")
	if creating {
		req.Header.Set("If-None-Match", "*")
	} else {
		req.Header.Set("If-Match", etag)
	}
	response, err := client.Do(req)
	if err != nil {
		return "", "", err
	}
	_ = response.Body.Close()
	if err := remoteStatus(response.StatusCode); err != nil {
		return "", "", err
	}
	writtenETag, _ := calendarETag(response.Header.Get("ETag"))
	return href, writtenETag, nil
}

func readRemoteCalendar(ctx context.Context, src source, href string) (syncedItem, error) {
	client, err := src.davClient()
	if err != nil {
		return syncedItem{}, err
	}
	resource := calendarResource{href: calendarObjectURL(src, href)}
	if err := loadCalendarData(ctx, client, &resource); err != nil {
		return syncedItem{}, err
	}
	if resource.deleted {
		return syncedItem{}, ErrNotFound
	}
	etag, err := calendarETag(resource.etag)
	if err != nil || etag == "" {
		return syncedItem{}, ErrConflict
	}
	cal, err := parseCalendar([]byte(resource.data))
	if err != nil {
		return syncedItem{}, err
	}
	data, err := encodeCalendar(cal)
	if err != nil {
		return syncedItem{}, err
	}
	return syncedItem{href: href, etag: etag, raw: data, cal: cal}, nil
}

func deleteRemote(ctx context.Context, src source, href, etag string, notify bool) error {
	if src.Kind != "caldav" || !src.Writable {
		return ErrReadOnly
	}
	if etag == "" {
		return fmt.Errorf("%w: sync the calendar before deleting", ErrConflict)
	}
	client, err := src.davClient()
	if err != nil {
		return err
	}
	target, err := client.Resolve(calendarObjectURL(src, href))
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, target, nil)
	if err != nil {
		return err
	}
	req.Header.Set("If-Match", etag)
	if !notify {
		req.Header.Set("Schedule-Reply", "F")
	}
	response, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }()
	return remoteStatus(response.StatusCode)
}

func remoteStatus(code int) error {
	switch {
	case code >= 200 && code < 300:
		return nil
	case code == http.StatusConflict || code == http.StatusPreconditionFailed:
		return ErrConflict
	case code == http.StatusForbidden || code == http.StatusMethodNotAllowed:
		return ErrReadOnly
	case code == http.StatusNotFound:
		return ErrNotFound
	default:
		return fmt.Errorf("calendar provider returned HTTP %d", code)
	}
}
