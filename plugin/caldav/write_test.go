package caldav

import (
	"context"
	"testing"
	"time"

	"github.com/novapixel1010/beaconcal/plugin/caldav/caldavtest"
)

func TestObjectWritesUseETags(t *testing.T) {
	srv := caldavtest.New("u", "p")
	defer srv.Close()
	calPath := srv.AddCalendar("c", "C", "")
	c, err := New(srv.URL+"/", "u", "p", 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	now := time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)
	f := EventFields{UID: "x1", Title: "One", Start: now, End: now.Add(time.Hour)}
	path := ObjectPathFor(calPath, f.UID)

	etag, err := c.PutObject(ctx, path, NewEventObject(f, now), Precondition{IfNoneMatch: true})
	if err != nil || etag == "" {
		t.Fatalf("create: %q %v", etag, err)
	}
	// Creating again must not overwrite.
	if _, err := c.PutObject(ctx, path, NewEventObject(f, now), Precondition{IfNoneMatch: true}); ErrorKind(err) != KindConflict {
		t.Fatalf("second create: %v", err)
	}
	obj, err := c.GetObject(ctx, path)
	if err != nil || obj.ETag != etag {
		t.Fatalf("get: %+v %v", obj, err)
	}
	f.Title = "Two"
	if err := UpdateEventObject(obj.Data, f, now); err != nil {
		t.Fatal(err)
	}
	etag2, err := c.PutObject(ctx, path, obj.Data, Precondition{IfMatch: etag})
	if err != nil || etag2 == etag {
		t.Fatalf("update: %q %v", etag2, err)
	}
	// A stale ETag is a conflict, for updates and deletes.
	if _, err := c.PutObject(ctx, path, obj.Data, Precondition{IfMatch: etag}); ErrorKind(err) != KindConflict {
		t.Fatalf("stale update: %v", err)
	}
	if err := c.DeleteObject(ctx, path, Precondition{IfMatch: etag}); ErrorKind(err) != KindConflict {
		t.Fatalf("stale delete: %v", err)
	}
	if err := c.DeleteObject(ctx, path, Precondition{IfMatch: etag2}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.GetObject(ctx, path); ErrorKind(err) != KindGone {
		t.Fatalf("get deleted: %v", err)
	}
	srv.SetReadOnly(true)
	if _, err := c.PutObject(ctx, path, obj.Data, Precondition{}); ErrorKind(err) != KindForbidden {
		t.Fatalf("read-only: %v", err)
	}
}
