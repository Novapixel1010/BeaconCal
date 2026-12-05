// Package caldavtest provides an in-memory CalDAV server for tests.
package caldavtest

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"time"

	"github.com/emersion/go-ical"
	"github.com/emersion/go-webdav/caldav"
)

// Server is an in-memory, basic-auth protected CalDAV server.
type Server struct {
	*httptest.Server
	Username, Password string

	mu        sync.Mutex
	calendars []caldav.Calendar
	objects   map[string][]caldav.CalendarObject // calendar path -> objects
	// Delay, if set, is applied to every request (to simulate timeouts).
	Delay time.Duration
}

// New starts a server with the given credentials.
func New(username, password string) *Server {
	s := &Server{Username: username, Password: password, objects: map[string][]caldav.CalendarObject{}}
	h := &caldav.Handler{Backend: backend{s}}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		delay := s.Delay
		s.mu.Unlock()
		if delay > 0 {
			select {
			case <-time.After(delay):
			case <-r.Context().Done():
				return
			}
		}
		u, p, ok := r.BasicAuth()
		if !ok || u != s.Username || p != s.Password {
			w.Header().Set("WWW-Authenticate", `Basic realm="test"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		h.ServeHTTP(w, r)
	}))
	return s
}

// SetDelay sets an artificial per-request delay.
func (s *Server) SetDelay(d time.Duration) {
	s.mu.Lock()
	s.Delay = d
	s.mu.Unlock()
}

// CalendarPath returns the path of the calendar with the given slug.
func CalendarPath(slug string) string { return "/user/calendars/" + slug + "/" }

// AddCalendar adds (or replaces) a calendar collection.
func (s *Server) AddCalendar(slug, name, color string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := CalendarPath(slug)
	s.removeLocked(p)
	s.calendars = append(s.calendars, caldav.Calendar{Path: p, Name: name, Color: color, SupportedComponentSet: []string{"VEVENT"}})
	return p
}

// RemoveCalendar deletes a calendar collection and its objects.
func (s *Server) RemoveCalendar(slug string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.removeLocked(CalendarPath(slug))
}

func (s *Server) removeLocked(p string) {
	out := s.calendars[:0]
	for _, c := range s.calendars {
		if c.Path != p {
			out = append(out, c)
		}
	}
	s.calendars = out
	delete(s.objects, p)
}

// AddICS adds a calendar object, given as iCalendar text, to a calendar.
func (s *Server) AddICS(slug, name, ics string) {
	cal, err := ical.NewDecoder(strings.NewReader(strings.ReplaceAll(ics, "\n", "\r\n"))).Decode()
	if err != nil {
		panic(fmt.Sprintf("caldavtest: bad ICS: %v", err))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p := CalendarPath(slug)
	s.objects[p] = append(s.objects[p], caldav.CalendarObject{Path: p + name + ".ics", Data: cal, ModTime: time.Now(), ETag: `"1"`})
}

type backend struct{ s *Server }

func (b backend) CurrentUserPrincipal(context.Context) (string, error) { return "/user/", nil }
func (b backend) CalendarHomeSetPath(context.Context) (string, error)  { return "/user/calendars/", nil }
func (b backend) CreateCalendar(context.Context, *caldav.Calendar) error {
	return fmt.Errorf("read-only test server")
}

func (b backend) ListCalendars(context.Context) ([]caldav.Calendar, error) {
	b.s.mu.Lock()
	defer b.s.mu.Unlock()
	return append([]caldav.Calendar(nil), b.s.calendars...), nil
}

func (b backend) GetCalendar(_ context.Context, path string) (*caldav.Calendar, error) {
	b.s.mu.Lock()
	defer b.s.mu.Unlock()
	for _, c := range b.s.calendars {
		if c.Path == path {
			return &c, nil
		}
	}
	return nil, fmt.Errorf("calendar %s not found", path)
}

func (b backend) GetCalendarObject(_ context.Context, path string, _ *caldav.CalendarCompRequest) (*caldav.CalendarObject, error) {
	b.s.mu.Lock()
	defer b.s.mu.Unlock()
	for _, objs := range b.s.objects {
		for _, o := range objs {
			if o.Path == path {
				return &o, nil
			}
		}
	}
	return nil, fmt.Errorf("object %s not found", path)
}

func (b backend) ListCalendarObjects(_ context.Context, path string, _ *caldav.CalendarCompRequest) ([]caldav.CalendarObject, error) {
	b.s.mu.Lock()
	defer b.s.mu.Unlock()
	return append([]caldav.CalendarObject(nil), b.s.objects[path]...), nil
}

// QueryCalendarObjects ignores the time-range filter, like some real servers,
// so that BeaconCal's local filtering is exercised.
func (b backend) QueryCalendarObjects(ctx context.Context, path string, _ *caldav.CalendarQuery) ([]caldav.CalendarObject, error) {
	return b.ListCalendarObjects(ctx, path, nil)
}

func (b backend) PutCalendarObject(context.Context, string, *ical.Calendar, *caldav.PutCalendarObjectOptions) (*caldav.CalendarObject, error) {
	return nil, fmt.Errorf("read-only test server")
}

func (b backend) DeleteCalendarObject(context.Context, string) error {
	return fmt.Errorf("read-only test server")
}
