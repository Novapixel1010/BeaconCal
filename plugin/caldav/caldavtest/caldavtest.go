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
	// readOnly makes every PUT and DELETE fail with 403.
	readOnly bool
	// redirectWrites, if set, answers every PUT/DELETE with a 301 to it.
	redirectWrites string
	// dropWrites answers PUTs with 201 without storing anything.
	dropWrites bool
	etagSeq    int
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
		if strings.HasSuffix(r.URL.Path, ".ics") && (r.Method == http.MethodGet || r.Method == http.MethodPut || r.Method == http.MethodDelete) {
			s.serveObject(w, r)
			return
		}
		h.ServeHTTP(w, r)
	}))
	return s
}

// SetRedirectWrites makes the server answer writes with a 301 to location
// ("" turns it off), like a misconfigured reverse proxy.
func (s *Server) SetRedirectWrites(location string) {
	s.mu.Lock()
	s.redirectWrites = location
	s.mu.Unlock()
}

// SetDropWrites makes the server report success for PUTs without storing
// the object.
func (s *Server) SetDropWrites(drop bool) {
	s.mu.Lock()
	s.dropWrites = drop
	s.mu.Unlock()
}

// SetReadOnly makes the server refuse writes (as a read-only share would).
func (s *Server) SetReadOnly(ro bool) {
	s.mu.Lock()
	s.readOnly = ro
	s.mu.Unlock()
}

func (s *Server) nextETagLocked() string {
	s.etagSeq++
	return fmt.Sprintf(`"%d"`, s.etagSeq+1)
}

// findLocked returns the calendar path and index of the object at path.
func (s *Server) findLocked(path string) (string, int) {
	for cp, objs := range s.objects {
		for i, o := range objs {
			if o.Path == path {
				return cp, i
			}
		}
	}
	return "", -1
}

// serveObject implements GET, PUT and DELETE of single calendar objects,
// with If-Match / If-None-Match preconditions.
func (s *Server) serveObject(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	path := r.URL.Path
	cp, i := s.findLocked(path)
	var cur *caldav.CalendarObject
	if i >= 0 {
		cur = &s.objects[cp][i]
	}
	if r.Method == http.MethodGet {
		if cur == nil {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", ical.MIMEType+"; charset=utf-8")
		w.Header().Set("ETag", cur.ETag)
		_ = ical.NewEncoder(w).Encode(cur.Data)
		return
	}
	if s.redirectWrites != "" {
		http.Redirect(w, r, s.redirectWrites, http.StatusMovedPermanently)
		return
	}
	if s.readOnly {
		http.Error(w, "this calendar is read-only", http.StatusForbidden)
		return
	}
	if s.dropWrites && r.Method == http.MethodPut {
		w.WriteHeader(http.StatusCreated)
		return
	}
	if m := r.Header.Get("If-Match"); m != "" && (cur == nil || (m != "*" && m != cur.ETag)) {
		http.Error(w, "precondition failed", http.StatusPreconditionFailed)
		return
	}
	if r.Header.Get("If-None-Match") == "*" && cur != nil {
		http.Error(w, "precondition failed", http.StatusPreconditionFailed)
		return
	}
	if r.Method == http.MethodDelete {
		if cur == nil {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		s.objects[cp] = append(s.objects[cp][:i:i], s.objects[cp][i+1:]...)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	// PUT
	dir := path[:strings.LastIndex(path, "/")+1]
	found := false
	for _, c := range s.calendars {
		found = found || c.Path == dir
	}
	if !found {
		http.Error(w, "no such calendar", http.StatusConflict)
		return
	}
	cal, err := ical.NewDecoder(r.Body).Decode()
	if err != nil {
		http.Error(w, "bad iCalendar: "+err.Error(), http.StatusBadRequest)
		return
	}
	obj := caldav.CalendarObject{Path: path, Data: cal, ModTime: time.Now(), ETag: s.nextETagLocked()}
	w.Header().Set("ETag", obj.ETag)
	if cur != nil {
		*cur = obj
		w.WriteHeader(http.StatusNoContent)
		return
	}
	s.objects[dir] = append(s.objects[dir], obj)
	w.WriteHeader(http.StatusCreated)
}

// Object returns a copy of the object at path, or nil.
func (s *Server) Object(path string) *caldav.CalendarObject {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp, i := s.findLocked(path)
	if i < 0 {
		return nil
	}
	o := s.objects[cp][i]
	return &o
}

// Objects returns copies of the objects in the calendar with slug.
func (s *Server) Objects(slug string) []caldav.CalendarObject {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]caldav.CalendarObject(nil), s.objects[CalendarPath(slug)]...)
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

// AddICS adds or replaces a calendar object, given as iCalendar text, to a calendar.
func (s *Server) AddICS(slug, name, ics string) {
	cal, err := ical.NewDecoder(strings.NewReader(strings.ReplaceAll(ics, "\n", "\r\n"))).Decode()
	if err != nil {
		panic(fmt.Sprintf("caldavtest: bad ICS: %v", err))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p := CalendarPath(slug)
	obj := caldav.CalendarObject{Path: p + name + ".ics", Data: cal, ModTime: time.Now(), ETag: s.nextETagLocked()}
	// Replace an existing object of the same name (a change made by another client).
	if cp, i := s.findLocked(obj.Path); i >= 0 {
		s.objects[cp][i] = obj
		return
	}
	s.objects[p] = append(s.objects[p], obj)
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
