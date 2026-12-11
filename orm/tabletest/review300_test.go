package tabletest

import (
	"testing"

	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/orm"
)

// Review 300: an event manager configured for an alias with SetConfig is
// the one the table is built with, as PHP's `$options += $this->_config`
// carries `eventManager`; before the fix the table got a manager of its
// own and listeners attached to the configured one never ran.
func TestLocatorSetConfigKeepsEventManager(t *testing.T) {
	l := newLocator()
	m := event.NewManager()
	if err := l.SetConfig("Articles", orm.TableOptions{TableConfig: orm.TableConfig{EventManager: m}}); err != nil {
		t.Fatal(err)
	}
	table := get(t, l, "Articles", orm.TableOptions{}).(*orm.Table[locatorRow])
	if got := table.EventManager(); got != m {
		t.Errorf("EventManager = %p, want the configured %p", got, m)
	}
}
