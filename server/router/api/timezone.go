package api

import (
	"net/http"
	"strings"
	"time"
)

// timezoneDTO is the calendar time zone setting.
type timezoneDTO struct {
	// Timezone is the zone chosen by an admin, or "" when none was chosen.
	Timezone string `json:"timezone"`
	// Effective is the zone in use: Timezone, or else Default.
	Effective string `json:"effective"`
	// Default is BEACONCAL_TIMEZONE, used when Timezone is "".
	Default string `json:"default"`
}

func (s *Service) timezoneDTO(r *http.Request) (timezoneDTO, error) {
	tz, err := s.Store.GetTimezoneSetting(r.Context())
	if err != nil {
		return timezoneDTO{}, err
	}
	return timezoneDTO{Timezone: tz, Effective: s.Syncer.Location(r.Context()).String(), Default: s.Syncer.DefaultLocation().String()}, nil
}

func (s *Service) handleGetTimezone(w http.ResponseWriter, r *http.Request) {
	d, err := s.timezoneDTO(r)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

// validTimezone reports whether name is an IANA zone name ("UTC" included).
func validTimezone(name string) bool {
	if name == "" || name == "Local" || strings.HasPrefix(name, "/") || strings.Contains(name, "..") {
		return false
	}
	_, err := time.LoadLocation(name)
	return err == nil
}

func (s *Service) handlePutTimezone(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Timezone string `json:"timezone"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	tz := strings.TrimSpace(req.Timezone)
	if tz != "" && !validTimezone(tz) {
		writeError(w, http.StatusBadRequest, "invalid_argument", "timezone must be an IANA time zone such as America/Chicago or Europe/Berlin (or empty for the server default)")
		return
	}
	before := s.Syncer.Location(r.Context()).String()
	if err := s.Store.SetTimezoneSetting(r.Context(), tz); err != nil {
		s.internalError(w, r, err)
		return
	}
	d, err := s.timezoneDTO(r)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if d.Effective != before {
		// Events with floating (zone-less) times depend on the zone.
		s.Syncer.Trigger()
	}
	writeJSON(w, http.StatusOK, d)
}
