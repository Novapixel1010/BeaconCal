package caldav

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"

	"github.com/emersion/go-ical"
)

// Error kinds for write operations, in addition to those of classify.
const (
	KindConflict  = "conflict"   // 412: the object changed on the server
	KindGone      = "gone"       // 404: the object no longer exists
	KindForbidden = "forbidden"  // 403/405: the server refused the change
	KindNotStored = "not_stored" // the server reported success but the event is not there
)

// Precondition is an If-Match / If-None-Match condition for a write.
type Precondition struct {
	// IfMatch is the ETag the object must still have ("" for none).
	IfMatch string
	// IfNoneMatch, when true, sends "If-None-Match: *" so an existing object
	// is never overwritten (used when creating).
	IfNoneMatch bool
}

func (c *Client) objectURL(path string) string {
	u := *c.endpoint
	u.Path, u.RawPath, u.RawQuery, u.Fragment = path, "", "", ""
	return u.String()
}

func (c *Client) do(ctx context.Context, method, path string, body []byte, pre Precondition) (*http.Response, error) {
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.objectURL(path), rd)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", ical.MIMEType+"; charset=utf-8")
	}
	if pre.IfMatch != "" {
		req.Header.Set("If-Match", pre.IfMatch)
	}
	if pre.IfNoneMatch {
		req.Header.Set("If-None-Match", "*")
	}
	resp, err := c.writeHC.Do(req)
	if err != nil {
		return nil, c.classify(err, strings.ToLower(method)+" "+path)
	}
	return resp, nil
}

func (c *Client) statusError(resp *http.Response, action string) error {
	msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	detail := strings.TrimSpace(string(msg))
	if len(detail) > 200 || strings.Contains(detail, "<") {
		detail = ""
	}
	host := c.endpoint.Host
	switch {
	case resp.StatusCode >= 300 && resp.StatusCode < 400:
		loc := resp.Header.Get("Location")
		if loc == "" {
			loc = "another address"
		}
		return &Error{Kind: "protocol", Message: fmt.Sprintf(
			"%s redirected the request to %s (HTTP %d) instead of trying to %s. BeaconCal does not follow redirects for writes; set the CalDAV server URL in BeaconCal to the address the server redirects to.",
			host, loc, resp.StatusCode, action)}
	}
	switch resp.StatusCode {
	case http.StatusPreconditionFailed:
		return &Error{Kind: KindConflict, Message: "The event was changed on the CalDAV server in the meantime. Fetch it again and retry."}
	case http.StatusNotFound, http.StatusGone:
		return &Error{Kind: KindGone, Message: "The event no longer exists on the CalDAV server."}
	case http.StatusUnauthorized:
		return &Error{Kind: "auth", Message: fmt.Sprintf("%s rejected BeaconCal's CalDAV credentials while trying to %s.", host, action)}
	case http.StatusForbidden, http.StatusMethodNotAllowed, http.StatusConflict:
		m := fmt.Sprintf("%s refused to %s (HTTP %d). The calendar may be read-only for this CalDAV account.", host, action, resp.StatusCode)
		if detail != "" {
			m += " Server said: " + detail
		}
		return &Error{Kind: KindForbidden, Message: m}
	default:
		m := fmt.Sprintf("%s failed to %s (HTTP %d).", host, action, resp.StatusCode)
		if detail != "" {
			m += " Server said: " + detail
		}
		return &Error{Kind: "protocol", Message: m}
	}
}

// GetObject downloads one calendar object with its current ETag.
func (c *Client) GetObject(ctx context.Context, path string) (*Object, error) {
	resp, err := c.do(ctx, http.MethodGet, path, nil, Precondition{})
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, c.statusError(resp, "read the event")
	}
	if mt, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type")); err == nil && !strings.EqualFold(mt, ical.MIMEType) {
		return nil, &Error{Kind: "protocol", Message: fmt.Sprintf("CalDAV server returned %q instead of iCalendar data.", mt)}
	}
	cal, err := ical.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode()
	if err != nil {
		return nil, &Error{Kind: "protocol", Message: "CalDAV server returned invalid iCalendar data: " + err.Error(), Err: err}
	}
	return &Object{Path: path, ETag: resp.Header.Get("ETag"), Data: cal}, nil
}

// PutObject creates or replaces a calendar object and returns its new ETag
// (which may be empty if the server does not report one).
func (c *Client) PutObject(ctx context.Context, path string, cal *ical.Calendar, pre Precondition) (string, error) {
	var buf bytes.Buffer
	if err := ical.NewEncoder(&buf).Encode(cal); err != nil {
		return "", fmt.Errorf("encode event: %w", err)
	}
	resp, err := c.do(ctx, http.MethodPut, path, buf.Bytes(), pre)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK {
		return "", c.statusError(resp, "save the event")
	}
	return resp.Header.Get("ETag"), nil
}

// DeleteObject deletes a calendar object.
func (c *Client) DeleteObject(ctx context.Context, path string, pre Precondition) error {
	resp, err := c.do(ctx, http.MethodDelete, path, nil, pre)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	return c.statusError(resp, "delete the event")
}

// VerifyObject reads back the object at path after a write and checks that
// it holds an event with the given UID. Some servers (or proxies in front of
// them) answer a write with success without storing anything; this turns
// that into an error instead of a silent loss.
func (c *Client) VerifyObject(ctx context.Context, path, uid string) (*Object, error) {
	obj, err := c.GetObject(ctx, path)
	if ErrorKind(err) == KindGone {
		return nil, &Error{Kind: KindNotStored, Message: fmt.Sprintf(
			"%s accepted the event but it cannot be found at %s afterwards, so it was not saved. Check that the CalDAV server URL points at the server itself (not a proxy or redirect) and that this account may write to the calendar.",
			c.endpoint.Host, path)}
	}
	if err != nil {
		return nil, err
	}
	for _, ev := range obj.Data.Events() {
		if got, _ := ev.Props.Text(ical.PropUID); got == uid {
			return obj, nil
		}
	}
	return nil, &Error{Kind: KindNotStored, Message: fmt.Sprintf(
		"%s accepted the event, but reading it back from %s returned different data, so it was not saved.", c.endpoint.Host, path)}
}

// ObjectPathFor returns the path for a new object with the given UID in a
// calendar collection.
func ObjectPathFor(calendarPath, uid string) string {
	if !strings.HasSuffix(calendarPath, "/") {
		calendarPath += "/"
	}
	return calendarPath + url.PathEscape(uid) + ".ics"
}

// ErrorKind returns the Kind of a CalDAV *Error, or "".
func ErrorKind(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Kind
	}
	return ""
}
