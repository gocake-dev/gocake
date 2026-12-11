package orm

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"

	"github.com/gocake-dev/gocake/event"
)

// Errors of the BehaviorRegistry.
var (
	// ErrBehaviorLoaded is returned by Load for a name that holds another
	// behavior, ObjectRegistry::_checkDuplicate.
	ErrBehaviorLoaded = errors.New("orm: behavior already loaded")
	// ErrUnknownBehavior is returned by Unload for a name that holds no
	// behavior, ObjectRegistry::get's "Unknown object".
	ErrUnknownBehavior = errors.New("orm: unknown behavior")
	// ErrBehaviorHooks is returned for a value that cannot take part in
	// its table: nil, or a value that implements no hook and no finder,
	// is no event.Subscriber and no BehaviorInitializer (a TimestampBehavior
	// passed by value instead of by pointer, say).
	ErrBehaviorHooks = errors.New("orm: behavior implements no hook")
)

// BehaviorInitializer is a behavior that needs its table, Behavior's
// constructor and initialize(): the registry calls InitializeBehavior
// with the table before subscribing the behavior, and does not load it
// when that returns an error. A behavior keeps the table to run queries
// (Behavior::table()).
type BehaviorInitializer interface {
	InitializeBehavior(table AnyTable) error
}

// BehaviorOption is a setting every behavior has, given to Load or
// AddBehavior: CakePHP's `priority` and `enabled` config keys.
type BehaviorOption func(*behaviorOptions)

type behaviorOptions struct {
	priority *int
	disabled bool
	finders  map[string]string // nil: ImplementedFinders
}

// BehaviorPriority binds the behavior's hooks at priority p (lower runs
// first; event.DefaultPriority otherwise), the `priority` config key. A
// behavior that is an event.Subscriber chooses its own priorities, as a
// behavior overriding implementedEvents does.
func BehaviorPriority(p int) BehaviorOption {
	return func(o *behaviorOptions) { o.priority = &p }
}

// BehaviorDisabled loads the behavior without subscribing it to the
// table's events (`enabled` => false): it is registered and reachable
// through Get, but none of its hooks run.
func BehaviorDisabled() BehaviorOption {
	return func(o *behaviorOptions) { o.disabled = true }
}

// BehaviorRegistry holds the behaviors of one table, CakePHP's
// BehaviorRegistry. NewTable makes it; Table.Behaviors returns it. Go
// finds no class by name, so a behavior is loaded as a value the
// application built, configured through its own typed fields. Behaviors
// subscribe to the table's current event manager.
type BehaviorRegistry struct {
	table AnyTable

	mu      sync.RWMutex
	loaded  []*loadedBehavior
	loading map[string]chan struct{}
}

type loadedBehavior struct {
	name       string
	behavior   Behavior
	subscriber *behaviorSubscriber // nil when loaded disabled
	finders    map[string]string   // lower-case finder name -> method
}

func newBehaviorRegistry(table AnyTable) *BehaviorRegistry {
	return &BehaviorRegistry{table: table}
}

// behaviorName is the name a behavior is registered under: the part of
// name after a plugin prefix ("TestPlugin.PersisterOne" is
// "PersisterOne"), as ObjectRegistry::load splits it.
func behaviorName(name string) string {
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		return name[i+1:]
	}
	return name
}

func checkBehavior(name string, b Behavior) error {
	if b == nil {
		return fmt.Errorf("%w: %q is nil", ErrBehaviorHooks, name)
	}
	_, sub := b.(event.Subscriber)
	_, ini := b.(BehaviorInitializer)
	if !sub && !ini && len(hookBindings(b)) == 0 && len(ImplementedFinders(b)) == 0 {
		return fmt.Errorf("%w: %q (%T)", ErrBehaviorHooks, name, b)
	}
	return nil
}

// sameBehavior reports whether a and b are the same behavior value; a
// type Go cannot compare is never the same rather than a panic.
func sameBehavior(a, b Behavior) bool {
	if reflect.TypeOf(a) != reflect.TypeOf(b) || !reflect.ValueOf(a).Comparable() {
		return false
	}
	return a == b
}

func (r *BehaviorRegistry) find(name string) int {
	for i, lb := range r.loaded {
		if lb.name == name {
			return i
		}
	}
	return -1
}

// Load registers b under name (a plugin prefix is dropped), initializes
// it with the table (BehaviorInitializer) and subscribes it to the
// table's events unless BehaviorDisabled is given, ObjectRegistry::load.
// Loading the same value under its name again does nothing; a different
// one is ErrBehaviorLoaded.
func (r *BehaviorRegistry) Load(name string, b Behavior, opts ...BehaviorOption) error {
	name = behaviorName(name)
	if err := checkBehavior(name, b); err != nil {
		return err
	}
	var o behaviorOptions
	for _, opt := range opts {
		opt(&o)
	}
	for {
		r.mu.Lock()
		if i := r.find(name); i >= 0 {
			same := sameBehavior(r.loaded[i].behavior, b)
			r.mu.Unlock()
			if same {
				return nil
			}
			return loadedError(name, r.table)
		}
		if ch, busy := r.loading[name]; busy {
			r.mu.Unlock()
			<-ch
			continue
		}
		ch := make(chan struct{})
		if r.loading == nil {
			r.loading = map[string]chan struct{}{}
		}
		r.loading[name] = ch
		r.mu.Unlock()
		defer func() {
			r.mu.Lock()
			delete(r.loading, name)
			r.mu.Unlock()
			close(ch)
		}()
		break
	}
	finders, err := behaviorFinders(b, o)
	if err != nil {
		return err
	}
	// InitializeBehavior runs outside the lock: it may look at the
	// table's other behaviors.
	if ini, ok := b.(BehaviorInitializer); ok {
		if err := ini.InitializeBehavior(r.table); err != nil {
			return fmt.Errorf("orm: initializing the %s behavior: %w", name, err)
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if i := r.find(name); i >= 0 {
		if sameBehavior(r.loaded[i].behavior, b) {
			return nil
		}
		return loadedError(name, r.table)
	}
	if err := r.checkFinders(name, b, finders); err != nil {
		return err
	}
	lb := &loadedBehavior{name: name, behavior: b, finders: finders}
	if !o.disabled {
		lb.subscriber = &behaviorSubscriber{name: name, behavior: b, priority: o.priority}
		r.table.EventManager().Subscribe(lb.subscriber)
	}
	r.loaded = append(r.loaded, lb)
	return nil
}

func loadedError(name string, table AnyTable) error {
	return fmt.Errorf("%w: the `%s` alias has already been loaded on %s", ErrBehaviorLoaded, name, table.Alias())
}

// Set registers b under name (a plugin prefix is dropped, as Load does),
// replacing (unloading) the behavior that held it, and subscribes it to
// the table's events, BehaviorRegistry::set. Unlike Load it does not
// initialize b: b was built for the table already. b provides its
// ImplementedFinders; one another behavior provides is ErrDuplicateFinder.
func (r *BehaviorRegistry) Set(name string, b Behavior) error {
	name = behaviorName(name)
	if err := checkBehavior(name, b); err != nil {
		return err
	}
	finders, err := behaviorFinders(b, behaviorOptions{})
	if err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.checkFinders(name, b, finders); err != nil {
		return err
	}
	if i := r.find(name); i >= 0 {
		r.unloadAt(i)
	}
	lb := &loadedBehavior{name: name, behavior: b, finders: finders, subscriber: &behaviorSubscriber{name: name, behavior: b}}
	r.table.EventManager().Subscribe(lb.subscriber)
	r.loaded = append(r.loaded, lb)
	return nil
}

// Unload removes the behavior registered under name and detaches its
// listeners and finders, BehaviorRegistry::unload (Table::removeBehavior). An unknown
// name is ErrUnknownBehavior.
func (r *BehaviorRegistry) Unload(name string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	i := r.find(name)
	if i < 0 {
		return fmt.Errorf("%w: unknown object `%s`", ErrUnknownBehavior, name)
	}
	r.unloadAt(i)
	return nil
}

func (r *BehaviorRegistry) unloadAt(i int) {
	if s := r.loaded[i].subscriber; s != nil {
		r.table.EventManager().Unsubscribe(s)
	}
	r.loaded = append(r.loaded[:i:i], r.loaded[i+1:]...)
}

// Get returns the behavior registered under name, Table::getBehavior;
// the caller asserts its type to call its methods:
//
//	ts, _ := table.Behaviors().Get("Timestamp")
//	ts.(*orm.TimestampBehavior).Now = clock
func (r *BehaviorRegistry) Get(name string) (Behavior, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if i := r.find(name); i >= 0 {
		return r.loaded[i].behavior, true
	}
	return nil, false
}

// Has reports whether a behavior is registered under name.
func (r *BehaviorRegistry) Has(name string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.find(name) >= 0
}

// Loaded returns the names of the registered behaviors in load order.
func (r *BehaviorRegistry) Loaded() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, len(r.loaded))
	for i, lb := range r.loaded {
		out[i] = lb.name
	}
	return out
}
