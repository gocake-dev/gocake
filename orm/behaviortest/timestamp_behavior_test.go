package behaviortest

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/orm"
)

// Specialed has the columns of TimestampBehaviorTest's table: datetime
// columns and a string one.
type Specialed struct {
	orm.Entity
	ID            int
	Username      string
	Created       *time.Time
	Modified      *time.Time
	DateSpecialed *time.Time
	TimestampStr  string
}

var specialEvents = map[string][]orm.TimestampField{"Something.special": {{Column: "date_specialed", When: orm.Always}}}

// Ports: ORM/Behavior/TimestampBehaviorTest::testImplementedEventsDefault, ORM/Behavior/TimestampBehaviorTest::testImplementedEventsCustom
// The behavior listens to exactly the events it is configured for, so a
// custom event can stamp a column without any save.
func TestTimestampImplementedEvents(t *testing.T) {
	if got := bindingNames(&orm.TimestampBehavior{}); !slices.Equal(got, []string{"Model.beforeSave"}) {
		t.Errorf("default events = %v", got)
	}
	if got := bindingNames(&orm.TimestampBehavior{Events: specialEvents}); !slices.Equal(got, []string{"Something.special"}) {
		t.Errorf("custom events = %v", got)
	}
}

// A custom event dispatched on the table's manager reaches the behavior
// loaded on the table, as CakePHP's implementedEvents subscribes it.
func TestTimestampCustomEventThroughTable(t *testing.T) {
	table := orm.NewTable[Specialed](orm.TableConfig{Alias: "Specialed"})
	table.AddBehavior("Timestamp", &orm.TimestampBehavior{Events: specialEvents, Now: func() time.Time { return fixedTS }})
	e := &Specialed{Username: "x"}
	ev := event.New("Something.special", table, map[string]any{"entity": e})
	if err := table.EventManager().Dispatch(context.Background(), ev); err != nil {
		t.Fatal(err)
	}
	if e.DateSpecialed == nil || !e.DateSpecialed.Equal(fixedTS) || e.Modified != nil {
		t.Errorf("date_specialed %v, modified %v", e.DateSpecialed, e.Modified)
	}
}

// Ports: ORM/Behavior/TimestampBehaviorTest::testTimeInstanceCreation
// Without a fixed time the behavior stamps the current time, also on an
// entity that was read (clean) and so counts as existing.
func TestTimestampCurrentTime(t *testing.T) {
	e := &Specialed{}
	e.Clean()
	before := time.Now().Truncate(time.Second)
	b := &orm.TimestampBehavior{}
	if err := b.HandleEvent(context.Background(), event.New(orm.EventBeforeSave, nil, map[string]any{"entity": e})); err != nil {
		t.Fatal(err)
	}
	if e.Modified == nil || e.Modified.Before(before) || e.Modified.After(time.Now()) {
		t.Errorf("modified = %v", e.Modified)
	}
	if e.Created != nil {
		t.Errorf("a clean entity is not new; created = %v", e.Created)
	}
}

// Ports: ORM/Behavior/TimestampBehaviorTest::testNonDateTimeTypeException
// Stamping a column that cannot hold a date-time is a configuration
// mistake that is reported instead of storing text into it.
func TestTimestampNonDateTimeColumn(t *testing.T) {
	b := &orm.TimestampBehavior{Events: map[string][]orm.TimestampField{orm.EventBeforeSave: {{Column: "timestamp_str", When: orm.Always}}}}
	e := &Specialed{}
	err := b.HandleEvent(context.Background(), saveEvent(e, true))
	if !errors.Is(err, orm.ErrTimestampColumnType) {
		t.Fatalf("err = %v", err)
	}
	if e.TimestampStr != "" {
		t.Errorf("timestamp_str = %q", e.TimestampStr)
	}
}

// Ports: ORM/Behavior/TimestampBehaviorTest::testGetTimestamp, ORM/Behavior/TimestampBehaviorTest::testGetTimestampPersists, ORM/Behavior/TimestampBehaviorTest::testGetTimestampRefreshes, ORM/Behavior/TimestampBehaviorTest::testSetTimestampExplicit
// The behavior's timestamp comes from its clock, is reused until a
// refresh is asked for, and an explicit one sticks: what makes a batch of
// saves share one time.
func TestTimestampValue(t *testing.T) {
	clock := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	b := &orm.TimestampBehavior{Now: func() time.Time { clock = clock.Add(time.Second); return clock }}
	first := b.Timestamp(false)
	if !first.Equal(time.Date(2026, 1, 1, 12, 0, 1, 0, time.UTC)) {
		t.Errorf("timestamp = %v, want the clock's time", first)
	}
	if again := b.Timestamp(false); !again.Equal(first) {
		t.Errorf("timestamp persists: %v, want %v", again, first)
	}
	if refreshed := b.Timestamp(true); refreshed.Equal(first) {
		t.Errorf("refresh should take a new time, got %v again", refreshed)
	}

	explicit := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	b.SetTimestamp(explicit)
	if got := b.Timestamp(false); !got.Equal(explicit) {
		t.Errorf("explicit timestamp = %v, want %v", got, explicit)
	}
	if !b.KeepTimestamp {
		t.Error("SetTimestamp should keep the timestamp for later events")
	}
	e := &Specialed{}
	if err := b.HandleEvent(context.Background(), saveEvent(e, true)); err != nil {
		t.Fatal(err)
	}
	if !e.Created.Equal(explicit) || !e.Modified.Equal(explicit) {
		t.Errorf("a save after SetTimestamp: created %v, modified %v, want %v", e.Created, e.Modified, explicit)
	}
}

// Ports: ORM/Behavior/TimestampBehaviorTest::testTouch, ORM/Behavior/TimestampBehaviorTest::testTouchNoop, ORM/Behavior/TimestampBehaviorTest::testTouchCustomEvent
// Touch marks an entity as modified without saving it, and touches only
// the columns that change on updates, so `created` is never moved.
func TestTimestampTouch(t *testing.T) {
	b := &orm.TimestampBehavior{}
	b.SetTimestamp(fixedTS)
	e := &Specialed{Username: "timestamp test"}
	touched, err := b.Touch(e, orm.EventBeforeSave)
	if err != nil || !touched {
		t.Fatalf("touch = %v, %v", touched, err)
	}
	if e.Modified == nil || !e.Modified.Equal(fixedTS) || e.Created != nil {
		t.Errorf("modified %v, created %v", e.Modified, e.Created)
	}

	// A dirty modified is overwritten: touching means "now".
	old := fixedTS.Add(-time.Hour)
	e = &Specialed{Modified: &old}
	e.SetDirty("modified", true)
	if touched, err := b.Touch(e, orm.EventBeforeSave); err != nil || !touched || !e.Modified.Equal(fixedTS) {
		t.Errorf("touch of a dirty modified = %v, %v, %v", touched, err, e.Modified)
	}

	noop := &orm.TimestampBehavior{Events: map[string][]orm.TimestampField{orm.EventBeforeSave: {{Column: "created", When: orm.New}}}}
	noop.SetTimestamp(fixedTS)
	e = &Specialed{Username: "timestamp test"}
	touched, err = noop.Touch(e, orm.EventBeforeSave)
	if err != nil || touched || e.Modified != nil || e.Created != nil {
		t.Errorf("noop touch = %v, %v; modified %v, created %v", touched, err, e.Modified, e.Created)
	}
	if touched, _ := b.Touch(e, "Unknown.event"); touched {
		t.Error("an event without columns touches nothing")
	}

	custom := &orm.TimestampBehavior{Events: specialEvents}
	custom.SetTimestamp(fixedTS)
	e = &Specialed{Username: "timestamp test"}
	touched, err = custom.Touch(e, "Something.special")
	if err != nil || !touched || e.DateSpecialed == nil || !e.DateSpecialed.Equal(fixedTS) || e.Created != nil {
		t.Errorf("custom touch = %v, %v; date_specialed %v, created %v", touched, err, e.DateSpecialed, e.Created)
	}
}
