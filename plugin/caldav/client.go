// Package caldav is BeaconCal's CalDAV client: it discovers a user's
// calendars and fetches their events, and writes single events on behalf of
// API keys with write access.
package caldav

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/emersion/go-webdav"
	"github.com/emersion/go-webdav/caldav"
)

// RemoteCalendar describes a calendar collection on the server.
type RemoteCalendar struct {
	// Path is the collection's absolute path on the server; it is stable and
	// used as the calendar's external ID.
	Path  string
	Name  string
	Color string
}

// Client talks to one CalDAV account.
type Client struct {
	endpoint *url.URL
	username string
	password string
	timeout  time.Duration
	rec      *statusRecorder
	hc       webdav.HTTPClient
	// writeHC is used for GET/PUT/DELETE of single objects. It does not
	// follow redirects: Go would turn a redirected PUT into a GET and
	// silently drop the event.
	writeHC webdav.HTTPClient
	dav     *webdav.Client
	cal     *caldav.Client
}

// New creates a client for the given server URL and credentials.
func New(serverURL, username, password string, timeout time.Duration) (*Client, error) {
	u, err := ValidateServerURL(serverURL)
	if err != nil {
		return nil, err
	}
	rec := &statusRecorder{next: &http.Client{Timeout: timeout}}
	var hc webdav.HTTPClient = rec
	if username != "" || password != "" {
		hc = webdav.HTTPClientWithBasicAuth(rec, username, password)
	}
	var writeHC webdav.HTTPClient = &http.Client{Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	if username != "" || password != "" {
		writeHC = webdav.HTTPClientWithBasicAuth(writeHC, username, password)
	}
	dav, err := webdav.NewClient(hc, u.String())
	if err != nil {
		return nil, err
	}
	cal, err := caldav.NewClient(hc, u.String())
	if err != nil {
		return nil, err
	}
	return &Client{endpoint: u, username: username, password: password, timeout: timeout, rec: rec, hc: hc, writeHC: writeHC, dav: dav, cal: cal}, nil
}

// ValidateServerURL checks that s is an absolute http(s) URL.
func ValidateServerURL(s string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(s))
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, errors.New("server URL must be an absolute http:// or https:// URL")
	}
	if u.User != nil {
		return nil, errors.New("server URL must not contain credentials; use the username and password fields")
	}
	return u, nil
}

// DiscoverCalendars finds the account's calendars. It accepts a server root,
// a principal URL, a calendar home URL, or a single calendar URL.
func (c *Client) DiscoverCalendars(ctx context.Context) ([]RemoteCalendar, error) {
	cals, err := c.discover(ctx)
	if err != nil {
		return nil, c.classify(err, "discover calendars")
	}
	out := make([]RemoteCalendar, 0, len(cals))
	seen := map[string]bool{}
	for _, cal := range cals {
		if seen[cal.Path] || !supportsEvents(cal) {
			continue
		}
		seen[cal.Path] = true
		name := strings.TrimSpace(cal.Name)
		if name == "" {
			name = lastSegment(cal.Path)
		}
		out = append(out, RemoteCalendar{Path: cal.Path, Name: name, Color: normalizeColor(cal.Color)})
	}
	return out, nil
}

func (c *Client) discover(ctx context.Context) ([]caldav.Calendar, error) {
	principal, perr := c.dav.FindCurrentUserPrincipal(ctx)
	if perr == nil && principal != "" {
		home, err := c.cal.FindCalendarHomeSet(ctx, principal)
		if err == nil && home != "" {
			return c.cal.FindCalendars(ctx, home)
		}
		if c.rec.authFailed() {
			return nil, err
		}
	}
	if c.rec.authFailed() || isNetworkError(perr) {
		return nil, perr
	}
	// The URL may itself be a calendar home or a calendar collection.
	cals, err := c.cal.FindCalendars(ctx, c.endpoint.Path)
	if err == nil && len(cals) > 0 {
		return cals, nil
	}
	if cal, cerr := c.cal.FindCalendar(ctx, c.endpoint.Path); cerr == nil {
		return []caldav.Calendar{*cal}, nil
	}
	// Last resort: RFC 6764 well-known location on the same host.
	if c.endpoint.Path == "" || c.endpoint.Path == "/" {
		wk := *c.endpoint
		wk.Path = "/.well-known/caldav"
		if wkc, werr := New(wk.String(), c.username, c.password, c.timeout); werr == nil {
			if p, err := wkc.dav.FindCurrentUserPrincipal(ctx); err == nil && p != "" {
				if home, err := wkc.cal.FindCalendarHomeSet(ctx, p); err == nil && home != "" {
					if found, err := wkc.cal.FindCalendars(ctx, home); err == nil {
						return found, nil
					}
				}
			}
		}
	}
	if err != nil {
		return nil, err
	}
	if perr != nil {
		return nil, perr
	}
	return cals, nil
}

// FetchEvents downloads the VEVENT objects of one calendar overlapping
// [start, end). The server is asked to filter by time range, but results are
// still filtered locally because not every server honours the filter.
func (c *Client) FetchEvents(ctx context.Context, calendarPath string, start, end time.Time) ([]Object, error) {
	query := &caldav.CalendarQuery{
		CompRequest: caldav.CalendarCompRequest{Name: "VCALENDAR", AllProps: true, AllComps: true},
		CompFilter: caldav.CompFilter{
			Name:  "VCALENDAR",
			Comps: []caldav.CompFilter{{Name: "VEVENT", Start: start.UTC(), End: end.UTC()}},
		},
	}
	objs, err := c.cal.QueryCalendar(ctx, calendarPath, query)
	if err != nil {
		return nil, c.classify(err, "fetch events")
	}
	out := make([]Object, 0, len(objs))
	for _, o := range objs {
		if o.Data != nil {
			out = append(out, Object{Path: o.Path, ETag: o.ETag, Data: o.Data})
		}
	}
	return out, nil
}

func supportsEvents(cal caldav.Calendar) bool {
	if len(cal.SupportedComponentSet) == 0 {
		return true
	}
	for _, c := range cal.SupportedComponentSet {
		if strings.EqualFold(c, "VEVENT") {
			return true
		}
	}
	return false
}

func lastSegment(p string) string {
	p = strings.TrimSuffix(p, "/")
	if i := strings.LastIndex(p, "/"); i >= 0 {
		p = p[i+1:]
	}
	if s, err := url.PathUnescape(p); err == nil {
		p = s
	}
	if p == "" {
		return "Calendar"
	}
	return p
}

// normalizeColor turns "#rrggbb" or "#rrggbbaa" into "#rrggbb"; anything else becomes "".
func normalizeColor(c string) string {
	c = strings.TrimSpace(c)
	if len(c) != 7 && len(c) != 9 || c[0] != '#' {
		return ""
	}
	for _, r := range c[1:] {
		if !strings.ContainsRune("0123456789abcdefABCDEF", r) {
			return ""
		}
	}
	return strings.ToLower(c[:7])
}

// statusRecorder wraps an HTTP client and remembers auth failures, so errors
// from the WebDAV library can be turned into actionable messages.
type statusRecorder struct {
	next *http.Client
	mu   sync.Mutex
	auth bool
	last int
}

func (r *statusRecorder) Do(req *http.Request) (*http.Response, error) {
	req.Header.Set("User-Agent", "BeaconCal (read-only CalDAV client)")
	resp, err := r.next.Do(req)
	if err == nil {
		r.mu.Lock()
		r.last = resp.StatusCode
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			r.auth = true
		}
		r.mu.Unlock()
	}
	return resp, err
}

func (r *statusRecorder) authFailed() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.auth
}

func (r *statusRecorder) lastStatus() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.last
}

// Error is a CalDAV failure with a message suitable for showing to admins.
type Error struct {
	Kind    string // timeout, network, tls, auth, not_found, protocol
	Message string
	Err     error
}

func (e *Error) Error() string { return e.Message }
func (e *Error) Unwrap() error { return e.Err }

func isNetworkError(err error) bool {
	if err == nil {
		return false
	}
	var ne net.Error
	var oe *net.OpError
	var de *net.DNSError
	return errors.As(err, &ne) || errors.As(err, &oe) || errors.As(err, &de)
}

func (c *Client) classify(err error, action string) error {
	host := c.endpoint.Host
	var de *net.DNSError
	var ne net.Error
	var certErr *tls.CertificateVerificationError
	var unknownAuth x509.UnknownAuthorityError
	var hostErr x509.HostnameError
	switch {
	case errors.Is(err, context.Canceled):
		return &Error{Kind: "timeout", Message: "CalDAV request was cancelled.", Err: err}
	case errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &ne) && ne.Timeout()):
		return &Error{Kind: "timeout", Err: err, Message: fmt.Sprintf(
			"Timed out after %s while trying to %s on %s. Check that the server URL is correct and reachable from BeaconCal.", c.timeout, action, host)}
	case errors.As(err, &de):
		return &Error{Kind: "network", Err: err, Message: fmt.Sprintf(
			"Could not resolve host %q. Check the server URL for typos.", de.Name)}
	case errors.As(err, &certErr) || errors.As(err, &unknownAuth) || errors.As(err, &hostErr):
		return &Error{Kind: "tls", Err: err, Message: fmt.Sprintf(
			"TLS certificate for %s could not be verified: %v", host, err)}
	case c.rec.authFailed():
		return &Error{Kind: "auth", Err: err, Message: fmt.Sprintf(
			"%s rejected the credentials (HTTP %d). Check the username and password; many providers (iCloud, Fastmail, Google) require an app-specific password.", host, c.rec.lastStatus())}
	case errors.As(err, &ne) || isNetworkError(err):
		return &Error{Kind: "network", Err: err, Message: fmt.Sprintf(
			"Could not connect to %s: %v. Check the server URL and port.", host, rootCause(err))}
	case c.rec.lastStatus() == http.StatusNotFound:
		return &Error{Kind: "not_found", Err: err, Message: fmt.Sprintf(
			"No CalDAV collection found at %s (HTTP 404). Use your provider's CalDAV URL, e.g. https://caldav.example.com/ or the calendar home URL.", c.endpoint)}
	default:
		return &Error{Kind: "protocol", Err: err, Message: fmt.Sprintf(
			"Failed to %s on %s: %v. Make sure the URL points to a CalDAV server.", action, host, err)}
	}
}

func rootCause(err error) error {
	for {
		u := errors.Unwrap(err)
		if u == nil {
			return err
		}
		err = u
	}
}
