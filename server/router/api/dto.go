package api

import (
	"time"

	"github.com/novapixel1010/beaconcal/store"
)

// Calendar status values shown to admins.
const (
	calendarStatusActive   = "active"
	calendarStatusDisabled = "disabled"
	calendarStatusMissing  = "missing"
)

func calendarStatus(c *store.Calendar) string {
	switch {
	case c.MissingSince != nil:
		return calendarStatusMissing
	case !c.Enabled:
		return calendarStatusDisabled
	default:
		return calendarStatusActive
	}
}

// publicCalendar is a calendar as exposed by read APIs.
type publicCalendar struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color"`
}

func toPublicCalendars(cals []*store.Calendar) []publicCalendar {
	out := make([]publicCalendar, len(cals))
	for i, c := range cals {
		out[i] = publicCalendar{ID: c.ID, Name: c.Name, Color: c.Color}
	}
	return out
}

type adminCalendar struct {
	ID                  int64      `json:"id"`
	ExternalID          string     `json:"external_id"`
	Name                string     `json:"name"`
	Color               string     `json:"color"`
	IsVisibleOnFrontend bool       `json:"is_visible_on_frontend"`
	Enabled             bool       `json:"enabled"`
	Status              string     `json:"status"`
	MissingSince        *time.Time `json:"missing_since"`
	SyncError           string     `json:"sync_error"`
	UpdatedAt           time.Time  `json:"updated_at"`
}

func toAdminCalendar(c *store.Calendar) adminCalendar {
	return adminCalendar{
		ID: c.ID, ExternalID: c.ExternalID, Name: c.Name, Color: c.Color,
		IsVisibleOnFrontend: c.IsVisibleOnFrontend, Enabled: c.Enabled, Status: calendarStatus(c),
		MissingSince: c.MissingSince, SyncError: c.SyncError, UpdatedAt: c.UpdatedAt,
	}
}

type event struct {
	ID          int64  `json:"id"`
	CalendarID  int64  `json:"calendar_id"`
	UID         string `json:"uid"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Location    string `json:"location"`
	// Start and End are in the calendar time zone (end exclusive).
	Start  time.Time `json:"start"`
	End    time.Time `json:"end"`
	AllDay bool      `json:"all_day"`
	// For all-day events, the calendar dates (end exclusive), independent of time zone.
	StartDate           string `json:"start_date,omitempty"`
	EndDate             string `json:"end_date,omitempty"`
	Timezone            string `json:"timezone"`
	IsRecurringInstance bool   `json:"is_recurring_instance"`
}

// toEvents converts events for API responses. start and end are given in
// the calendar time zone loc (RFC 3339 with that zone's offset). All-day
// events are calendar dates: they are given as midnight in loc of their
// start_date and end_date.
func toEvents(evs []*store.Event, loc *time.Location) []event {
	out := make([]event, len(evs))
	for i, e := range evs {
		out[i] = event{
			ID: e.ID, CalendarID: e.CalendarID, UID: e.ExternalUID, Title: e.Title,
			Description: e.Description, Location: e.Location, Start: e.StartAt.In(loc), End: e.EndAt.In(loc),
			AllDay: e.AllDay, Timezone: e.Timezone, IsRecurringInstance: e.IsRecurringInstance,
		}
		if e.AllDay {
			s, en := e.StartAt.UTC(), e.EndAt.UTC()
			out[i].StartDate = s.Format(time.DateOnly)
			out[i].EndDate = en.Format(time.DateOnly)
			out[i].Start = time.Date(s.Year(), s.Month(), s.Day(), 0, 0, 0, 0, loc)
			out[i].End = time.Date(en.Year(), en.Month(), en.Day(), 0, 0, 0, 0, loc)
		}
	}
	return out
}

type apiKeyCalendar struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Color  string `json:"color"`
	Status string `json:"status"`
	// IsVisibleOnFrontend lets admins see which grants are API-only.
	IsVisibleOnFrontend bool `json:"is_visible_on_frontend"`
}

type apiKeyDTO struct {
	ID          int64            `json:"id"`
	Name        string           `json:"name"`
	KeyPrefix   string           `json:"key_prefix"`
	Status      string           `json:"status"`      // active, revoked
	AccessMode  string           `json:"access_mode"` // read, write
	CreatedAt   time.Time        `json:"created_at"`
	LastUsedAt  *time.Time       `json:"last_used_at"`
	RevokedAt   *time.Time       `json:"revoked_at"`
	CalendarIDs []int64          `json:"calendar_ids"`
	Calendars   []apiKeyCalendar `json:"calendars"`
}

func toAPIKey(k *store.APIKey, cals map[int64]*store.Calendar) apiKeyDTO {
	d := apiKeyDTO{
		ID: k.ID, Name: k.Name, KeyPrefix: k.KeyPrefix, Status: "active", AccessMode: k.AccessMode, CreatedAt: k.CreatedAt,
		LastUsedAt: k.LastUsedAt, RevokedAt: k.RevokedAt, CalendarIDs: k.CalendarIDs, Calendars: []apiKeyCalendar{},
	}
	if k.RevokedAt != nil {
		d.Status = "revoked"
	}
	for _, id := range k.CalendarIDs {
		if c, ok := cals[id]; ok {
			d.Calendars = append(d.Calendars, apiKeyCalendar{ID: c.ID, Name: c.Name, Color: c.Color,
				Status: calendarStatus(c), IsVisibleOnFrontend: c.IsVisibleOnFrontend})
		}
	}
	return d
}

type caldavConfigDTO struct {
	Configured          bool       `json:"configured"`
	ServerURL           string     `json:"server_url"`
	Username            string     `json:"username"`
	HasPassword         bool       `json:"has_password"`
	SyncIntervalSeconds int        `json:"sync_interval_seconds"`
	LastSyncedAt        *time.Time `json:"last_synced_at"`
	LastSyncStatus      string     `json:"last_sync_status"`
	LastSyncError       string     `json:"last_sync_error"`
}

func toCalDAVConfig(c *store.CalDAVConfig) caldavConfigDTO {
	return caldavConfigDTO{
		Configured: true, ServerURL: c.ServerURL, Username: c.Username, HasPassword: c.EncryptedPassword != "",
		SyncIntervalSeconds: c.SyncIntervalSeconds, LastSyncedAt: c.LastSyncedAt,
		LastSyncStatus: c.LastSyncStatus, LastSyncError: c.LastSyncError,
	}
}
