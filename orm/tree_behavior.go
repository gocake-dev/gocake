package orm

import (
	"context"
	"errors"
	"fmt"
	"math"
	"reflect"
	"strings"
	"sync"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/event"
)

// ErrTree is returned by TreeBehavior when an invalid tree operation is
// attempted (setting a node as its own parent, creating a cycle, or missing
// required finder arguments).
var ErrTree = errors.New("orm: tree behavior")

// TreeScopeFunc applies a scope condition to a query's Where clause (Select,
// Update, or Delete). TreeBehavior.Scope accepts either a TreeScopeFunc or
// any condition value accepted by Where (such as map[string]any).
type TreeScopeFunc func(where func(conditions any, types ...map[string]string))

// TreeChildrenOptions configures the "children" finder of TreeBehavior.
type TreeChildrenOptions struct {
	Context context.Context
	For     any
	Direct  bool
}

// TreePathOptions configures the "path" finder of TreeBehavior.
type TreePathOptions struct {
	Context context.Context
	For     any
}

// TreeListOptions configures TreeBehavior.TreeList and FormatTreeList.
type TreeListOptions struct {
	// KeyPath is the column/field name for each entry's key (primary key when empty).
	KeyPath string
	// ValuePath is the column/field name for each entry's value (display field when empty).
	ValuePath string
	// KeyFunc computes the key from a row map; overrides KeyPath when set.
	KeyFunc func(row map[string]any) any
	// ValueFunc computes the value from a row map; overrides ValuePath when set.
	ValueFunc func(row map[string]any) any
	// Spacer is repeated once per nesting depth before the value ("_" when empty).
	Spacer string
}

// TreeBehavior manages a table as a Modified Preorder Tree Traversal (MPTT)
// nested set, CakePHP's TreeBehavior. Attach it with Table.AddBehavior("Tree",
// &orm.TreeBehavior{...}).
type TreeBehavior struct {
	// Parent is the parent foreign key column ("parent_id" when empty).
	Parent string
	// Left is the left boundary column ("lft" when empty).
	Left string
	// Right is the right boundary column ("rght" when empty).
	Right string
	// Scope restricts all tree queries and mutations to a subset of rows: a
	// Where condition (e.g. map[string]any{"menu": "main-menu"}) or a
	// TreeScopeFunc (or func(AnyQuery) AnyQuery for select queries).
	Scope any
	// Level is an optional column storing the depth of each node (0 for roots).
	Level string
	// RecoverOrder is the ORDER BY clause used by Recover (primary key when nil).
	RecoverOrder any
	// CascadeCallbacks deletes subtree descendants individually through
	// Table.Delete so their callbacks and dependent associations run.
	CascadeCallbacks bool

	mu         sync.RWMutex
	table      AnyTable
	primaryKey string
}

// InitializeBehavior binds the behavior to table, Behavior::initialize.
func (b *TreeBehavior) InitializeBehavior(table AnyTable) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.Parent == "" {
		b.Parent = "parent_id"
	}
	if b.Left == "" {
		b.Left = "lft"
	}
	if b.Right == "" {
		b.Right = "rght"
	}
	b.table = table
	if pk := table.PrimaryKey(); len(pk) > 0 {
		b.primaryKey = pk[0]
	}
	return nil
}

// SetScope replaces the behavior's Scope (nil clears it).
func (b *TreeBehavior) SetScope(scope any) {
	b.mu.Lock()
	b.Scope = scope
	b.mu.Unlock()
}

// SetLevel replaces the behavior's Level column name ("" disables level tracking).
func (b *TreeBehavior) SetLevel(level string) {
	b.mu.Lock()
	b.Level = level
	b.mu.Unlock()
}

// SetCascadeCallbacks sets whether deleting a node cascades through Table.Delete.
func (b *TreeBehavior) SetCascadeCallbacks(on bool) {
	b.mu.Lock()
	b.CascadeCallbacks = on
	b.mu.Unlock()
}

type treeConfig struct {
	table            AnyTable
	primaryKey       string
	parent           string
	left             string
	right            string
	scope            any
	level            string
	recoverOrder     any
	cascadeCallbacks bool
}

func (b *TreeBehavior) cfg() treeConfig {
	b.mu.RLock()
	defer b.mu.RUnlock()
	parent := b.Parent
	if parent == "" {
		parent = "parent_id"
	}
	left := b.Left
	if left == "" {
		left = "lft"
	}
	right := b.Right
	if right == "" {
		right = "rght"
	}
	return treeConfig{
		table:            b.table,
		primaryKey:       b.primaryKey,
		parent:           parent,
		left:             left,
		right:            right,
		scope:            b.Scope,
		level:            b.Level,
		recoverOrder:     b.RecoverOrder,
		cascadeCallbacks: b.CascadeCallbacks,
	}
}

// BeforeSave manages lft, rght, and level values when inserting or re-parenting
// a node, TreeBehavior::beforeSave.
func (b *TreeBehavior) BeforeSave(ctx context.Context, _ *event.Event, entity any, isNew bool) error {
	c := b.cfg()
	parent, _ := ColumnValue(entity, c.parent)
	pk, _ := ColumnValue(entity, c.primaryKey)
	dirty := true
	if d, ok := entity.(DirtyTracker); ok {
		dirty = d.IsDirty(c.parent)
	}

	if hasTreeValue(parent) && hasTreeValue(pk) && keyOf(pk) == keyOf(parent) {
		return fmt.Errorf("%w: cannot set a node's parent as itself", ErrTree)
	}

	if isNew {
		if hasTreeValue(parent) {
			parentNode, err := b.getNode(ctx, c, parent)
			if err != nil {
				return err
			}
			edge, _ := intColumn(parentNode, c.right)
			if err := setTreeColumn(entity, c.left, edge, true); err != nil {
				return err
			}
			if err := setTreeColumn(entity, c.right, edge+1, true); err != nil {
				return err
			}
			if err := b.sync(ctx, c, 2, "+", syncGte, edge, 0, false); err != nil {
				return err
			}
			if c.level != "" {
				parentLevel, _ := intColumn(parentNode, c.level)
				if err := setTreeColumn(entity, c.level, parentLevel+1, true); err != nil {
					return err
				}
			}
			return nil
		}

		edge, err := b.getMax(ctx, c)
		if err != nil {
			return err
		}
		if err := setTreeColumn(entity, c.left, edge+1, true); err != nil {
			return err
		}
		if err := setTreeColumn(entity, c.right, edge+2, true); err != nil {
			return err
		}
		if c.level != "" {
			if err := setTreeColumn(entity, c.level, 0, true); err != nil {
				return err
			}
		}
		return nil
	}

	if dirty {
		if hasTreeValue(parent) {
			if err := b.setParent(ctx, c, entity, parent); err != nil {
				return err
			}
			if c.level != "" {
				parentNode, err := b.getNode(ctx, c, parent)
				if err != nil {
					return err
				}
				parentLevel, _ := intColumn(parentNode, c.level)
				if err := setTreeColumn(entity, c.level, parentLevel+1, true); err != nil {
					return err
				}
			}
			return nil
		}

		if err := b.setAsRoot(ctx, c, entity); err != nil {
			return err
		}
		if c.level != "" {
			if err := setTreeColumn(entity, c.level, 0, true); err != nil {
				return err
			}
		}
	}
	return nil
}

// AfterSave updates descendant levels when an existing node was moved,
// TreeBehavior::afterSave.
func (b *TreeBehavior) AfterSave(ctx context.Context, _ *event.Event, entity any, isNew bool) error {
	c := b.cfg()
	if c.level == "" || isNew {
		return nil
	}
	return b.setChildrenLevel(ctx, c, entity)
}

func (b *TreeBehavior) setChildrenLevel(ctx context.Context, c treeConfig, entity any) error {
	left, _ := intColumn(entity, c.left)
	right, _ := intColumn(entity, c.right)
	if left+1 == right {
		return nil
	}
	pkVal, _ := ColumnValue(entity, c.primaryKey)
	entityLevel, _ := intColumn(entity, c.level)
	depths := map[string]int{keyOf(pkVal): entityLevel}

	q := c.table.FindAny("")
	q, err := b.childrenQuery(ctx, c, q, pkVal, false)
	if err != nil {
		return err
	}
	children, err := q.Select(c.primaryKey, c.parent, c.level).OrderByAsc(c.table.AliasField(c.left)).All(ctx)
	if err != nil {
		return err
	}
	for _, node := range children {
		parentVal, _ := ColumnValue(node, c.parent)
		nodePK, _ := ColumnValue(node, c.primaryKey)
		depth := depths[keyOf(parentVal)] + 1
		depths[keyOf(nodePK)] = depth
		if _, err := c.table.UpdateAll(ctx, map[string]any{c.level: depth}, map[string]any{c.primaryKey: nodePK}); err != nil {
			return err
		}
	}
	return nil
}

// BeforeDelete removes the deleted node's subtree and closes the MPTT gap,
// TreeBehavior::beforeDelete.
func (b *TreeBehavior) BeforeDelete(ctx context.Context, _ *event.Event, entity any) error {
	c := b.cfg()
	if err := b.ensureFields(ctx, c, entity); err != nil {
		return err
	}
	left, _ := intColumn(entity, c.left)
	right, _ := intColumn(entity, c.right)
	diff := right - left + 1

	if diff > 2 {
		if c.cascadeCallbacks {
			ident := database.NewIdentifierExpression(c.table.AliasField(c.left))
			q := b.applyScopeQuery(c, c.table.FindAny("")).Where(database.NewQueryExpression(nil, nil, "AND").Gte(ident, left+1).Lte(ident, right-1))
			entities, err := q.All(ctx)
			if err != nil {
				return err
			}
			for _, child := range entities {
				if _, err := c.table.DeleteAny(ctx, child, Atomic(false)); err != nil {
					return err
				}
			}
		} else {
			dq, err := c.table.DeleteQuery(ctx)
			if err != nil {
				return err
			}
			b.applyScopeDelete(c, dq)
			ident := database.NewIdentifierExpression(c.left)
			dq.Where(database.NewQueryExpression(nil, dq.TypeMap(), "AND").Gte(ident, left+1).Lte(ident, right-1))
			if _, err := dq.Execute(ctx); err != nil {
				return err
			}
		}
	}

	return b.sync(ctx, c, diff, "-", syncGt, right, 0, false)
}

func (b *TreeBehavior) setParent(ctx context.Context, c treeConfig, entity any, parent any) error {
	parentNode, err := b.getNode(ctx, c, parent)
	if err != nil {
		return err
	}
	if err := b.ensureFields(ctx, c, entity); err != nil {
		return err
	}
	parentLeft, _ := intColumn(parentNode, c.left)
	parentRight, _ := intColumn(parentNode, c.right)
	left, _ := intColumn(entity, c.left)
	right, _ := intColumn(entity, c.right)

	if parentLeft > left && parentLeft < right {
		pkVal, _ := ColumnValue(entity, c.primaryKey)
		return fmt.Errorf("%w: cannot use node `%v` as parent for entity `%v`", ErrTree, derefAny(parent), derefAny(pkVal))
	}

	// Values for moving to the left
	diff := right - left + 1
	targetLeft := parentRight
	targetRight := diff + parentRight - 1
	minBound := parentRight
	maxBound := left - 1

	if left < targetLeft {
		// Moving to the right
		targetLeft = parentRight - diff
		targetRight = parentRight - 1
		minBound = right + 1
		maxBound = parentRight - 1
		diff *= -1
	}

	if right-left > 1 {
		internalLeft := left + 1
		internalRight := right - 1
		if err := b.sync(ctx, c, targetLeft-left, "+", syncBetween, internalLeft, internalRight, true); err != nil {
			return err
		}
	}

	if err := b.sync(ctx, c, diff, "+", syncBetween, minBound, maxBound, false); err != nil {
		return err
	}

	if right-left > 1 {
		if err := b.unmarkInternalTree(ctx, c); err != nil {
			return err
		}
	}

	if err := setTreeColumn(entity, c.left, targetLeft, true); err != nil {
		return err
	}
	return setTreeColumn(entity, c.right, targetRight, true)
}

func (b *TreeBehavior) setAsRoot(ctx context.Context, c treeConfig, entity any) error {
	edge, err := b.getMax(ctx, c)
	if err != nil {
		return err
	}
	if err := b.ensureFields(ctx, c, entity); err != nil {
		return err
	}
	left, _ := intColumn(entity, c.left)
	right, _ := intColumn(entity, c.right)
	diff := right - left

	if right-left > 1 {
		internalLeft := left + 1
		internalRight := right - 1
		if err := b.sync(ctx, c, edge-diff-left, "+", syncBetween, internalLeft, internalRight, true); err != nil {
			return err
		}
	}

	if err := b.sync(ctx, c, diff+1, "-", syncBetween, right, edge, false); err != nil {
		return err
	}

	if right-left > 1 {
		if err := b.unmarkInternalTree(ctx, c); err != nil {
			return err
		}
	}

	if err := setTreeColumn(entity, c.left, edge-diff, true); err != nil {
		return err
	}
	return setTreeColumn(entity, c.right, edge, true)
}

func (b *TreeBehavior) unmarkInternalTree(ctx context.Context, c treeConfig) error {
	uq, err := c.table.UpdateQuery(ctx)
	if err != nil {
		return err
	}
	leftIdent := database.NewIdentifierExpression(c.left)
	rightIdent := database.NewIdentifierExpression(c.right)
	leftInv := database.NewQueryExpression(nil, uq.TypeMap(), "*").Add("-1", nil).Add(leftIdent, nil)
	rightInv := database.NewQueryExpression(nil, uq.TypeMap(), "*").Add("-1", nil).Add(rightIdent, nil)
	uq.Set(c.left, leftInv)
	uq.Set(c.right, rightInv)
	uq.Where(database.NewQueryExpression(nil, uq.TypeMap(), "AND").Lt(leftIdent, 0))
	_, err = uq.Execute(ctx)
	return err
}

// FindPath is the "path" custom finder returning ancestors from root down to
// the target node, TreeBehavior::findPath. Pass the node id as the first
// argument (or TreePathOptions{For: id, Context: ctx}).
func (b *TreeBehavior) FindPath(q AnyQuery, args ...any) (AnyQuery, error) {
	c := b.cfg()
	ctx := context.Background()
	var forID any
	switch len(args) {
	case 0:
		return nil, fmt.Errorf("%w: FindPath requires a node id", ErrTree)
	default:
		if opts, ok := args[0].(TreePathOptions); ok {
			forID = opts.For
			if opts.Context != nil {
				ctx = opts.Context
			}
		} else {
			forID = args[0]
			if len(args) > 1 {
				if c2, ok := args[1].(context.Context); ok && c2 != nil {
					ctx = c2
				}
			}
		}
	}
	if forID == nil {
		return nil, fmt.Errorf("%w: FindPath requires a node id", ErrTree)
	}
	left := c.table.AliasField(c.left)
	right := c.table.AliasField(c.right)
	node, err := c.table.GetAny(ctx, forID, GetOptions{
		Options: FindOptions{Fields: []any{left, right}},
	})
	if err != nil {
		return nil, err
	}
	l, _ := intColumn(node, c.left)
	r, _ := intColumn(node, c.right)
	return b.applyScopeQuery(c, q).Where(map[string]any{
		left + " <=":  l,
		right + " >=": r,
	}).OrderByAsc(left), nil
}

// FindChildren is the "children" custom finder returning descendants of a
// node, TreeBehavior::findChildren. Arguments may be (forID), (forID, direct),
// or (TreeChildrenOptions{For: id, Direct: direct, Context: ctx}).
func (b *TreeBehavior) FindChildren(q AnyQuery, args ...any) (AnyQuery, error) {
	c := b.cfg()
	ctx := context.Background()
	var forID any
	var direct bool
	if len(args) == 0 {
		return nil, fmt.Errorf("%w: FindChildren requires a node id", ErrTree)
	}
	if opts, ok := args[0].(TreeChildrenOptions); ok {
		forID = opts.For
		direct = opts.Direct
		if opts.Context != nil {
			ctx = opts.Context
		}
	} else {
		forID = args[0]
		if len(args) > 1 {
			if d, ok := args[1].(bool); ok {
				direct = d
			} else if c2, ok := args[1].(context.Context); ok && c2 != nil {
				ctx = c2
			}
		}
		if len(args) > 2 {
			if c2, ok := args[2].(context.Context); ok && c2 != nil {
				ctx = c2
			}
		}
	}
	if forID == nil {
		return nil, fmt.Errorf("%w: FindChildren requires a node id", ErrTree)
	}
	return b.childrenQuery(ctx, c, q, forID, direct)
}

func (b *TreeBehavior) childrenQuery(ctx context.Context, c treeConfig, q AnyQuery, forID any, direct bool) (AnyQuery, error) {
	parent := c.table.AliasField(c.parent)
	left := c.table.AliasField(c.left)
	right := c.table.AliasField(c.right)

	if !q.HasOrder() {
		q.OrderByAsc(left)
	}
	if direct {
		return b.applyScopeQuery(c, q).Where(map[string]any{parent: forID}), nil
	}
	node, err := b.getNode(ctx, c, forID)
	if err != nil {
		return nil, err
	}
	l, _ := intColumn(node, c.left)
	r, _ := intColumn(node, c.right)
	return b.applyScopeQuery(c, q).Where(map[string]any{
		right + " <": r,
		left + " >":  l,
	}), nil
}

// FindTreeList is the "treeList" custom finder: it applies the tree scope and
// orders by the left column ascending. To materialize the formatted indented
// list entries, pass the query to TreeBehavior.TreeList or FormatTreeList.
func (b *TreeBehavior) FindTreeList(q AnyQuery, _ ...any) (AnyQuery, error) {
	c := b.cfg()
	left := c.table.AliasField(c.left)
	return b.applyScopeQuery(c, q).OrderByAsc(left), nil
}

// TreeList runs a scoped query ordered by lft ASC and returns a flat list of
// ListEntry pairs whose values are indented by Spacer according to depth,
// TreeBehavior::findTreeList.
func (b *TreeBehavior) TreeList(ctx context.Context, q AnyQuery, opts ...TreeListOptions) ([]ListEntry, error) {
	c := b.cfg()
	if q == nil {
		q = c.table.FindAny("")
	}
	left := c.table.AliasField(c.left)
	q = b.applyScopeQuery(c, q)
	if !q.HasOrder() {
		q = q.OrderByAsc(left)
	}
	return b.FormatTreeList(ctx, q, opts...)
}

// FormatTreeList threads q's rows by the tree's parent column and flattens
// them into indented ListEntry items, TreeBehavior::formatTreeList.
func (b *TreeBehavior) FormatTreeList(ctx context.Context, q AnyQuery, opts ...TreeListOptions) ([]ListEntry, error) {
	c := b.cfg()
	var opt TreeListOptions
	if len(opts) > 0 {
		opt = opts[0]
	}
	if opt.Spacer == "" {
		opt.Spacer = "_"
	}
	if opt.KeyPath == "" && opt.KeyFunc == nil {
		opt.KeyPath = c.primaryKey
	}
	if opt.ValuePath == "" && opt.ValueFunc == nil {
		display, err := c.table.DisplayField(ctx)
		if err != nil {
			return nil, err
		}
		if len(display) > 0 {
			opt.ValuePath = display[0]
		}
	}
	roots, err := q.ThreadedRows(ctx, ThreadOptions{
		KeyField:    []string{c.primaryKey},
		ParentField: []string{c.parent},
		NestingKey:  "children",
	})
	if err != nil {
		return nil, err
	}
	var out []ListEntry
	var walk func(nodes []map[string]any, depth int)
	walk = func(nodes []map[string]any, depth int) {
		prefix := strings.Repeat(opt.Spacer, depth)
		for _, node := range nodes {
			var k any
			if opt.KeyFunc != nil {
				k = opt.KeyFunc(node)
			} else {
				k = node[opt.KeyPath]
			}
			var v any
			if opt.ValueFunc != nil {
				v = opt.ValueFunc(node)
			} else {
				v = node[opt.ValuePath]
			}
			out = append(out, ListEntry{Key: k, Value: prefix + fmt.Sprint(v)})
			if kids, ok := node["children"].([]map[string]any); ok && len(kids) > 0 {
				walk(kids, depth+1)
			}
		}
	}
	walk(roots, 0)
	return out, nil
}

// ChildCount returns the number of descendants of node (all descendants when
// direct is false, or immediate children when direct is true),
// TreeBehavior::childCount.
func (b *TreeBehavior) ChildCount(ctx context.Context, node any, direct bool) (int, error) {
	c := b.cfg()
	if direct {
		parent := c.table.AliasField(c.parent)
		pkVal, _ := ColumnValue(node, c.primaryKey)
		return b.applyScopeQuery(c, c.table.FindAny("")).
			Where(map[string]any{parent: pkVal}).
			Count(ctx)
	}
	if err := b.ensureFields(ctx, c, node); err != nil {
		return 0, err
	}
	left, _ := intColumn(node, c.left)
	right, _ := intColumn(node, c.right)
	return (right - left - 1) / 2, nil
}

// RemoveFromTree moves node to the end of the tree as a root and promotes its
// direct children up one level without deleting node,
// TreeBehavior::removeFromTree.
func (b *TreeBehavior) RemoveFromTree(ctx context.Context, node any) (bool, error) {
	c := b.cfg()
	conn, err := c.table.Connection()
	if err != nil {
		return false, err
	}
	var ok bool
	err = conn.Transactional(ctx, func(ctx context.Context) error {
		if err := b.ensureFields(ctx, c, node); err != nil {
			return err
		}
		var err error
		ok, err = b.removeFromTree(ctx, c, node)
		return err
	})
	return ok, err
}

func (b *TreeBehavior) removeFromTree(ctx context.Context, c treeConfig, node any) (bool, error) {
	left, _ := intColumn(node, c.left)
	right, _ := intColumn(node, c.right)
	parent, _ := ColumnValue(node, c.parent)

	if err := setTreeColumn(node, c.parent, nil, true); err != nil {
		return false, err
	}
	if right-left == 1 {
		return c.table.SaveAny(ctx, node)
	}

	pkVal, _ := ColumnValue(node, c.primaryKey)
	if _, err := c.table.UpdateAll(ctx, map[string]any{c.parent: parent}, map[string]any{c.parent: pkVal}); err != nil {
		return false, err
	}
	if err := b.sync(ctx, c, 1, "-", syncBetween, left+1, right-1, false); err != nil {
		return false, err
	}
	if err := b.sync(ctx, c, 2, "-", syncGt, right, 0, false); err != nil {
		return false, err
	}
	edge, err := b.getMax(ctx, c)
	if err != nil {
		return false, err
	}
	if err := setTreeColumn(node, c.left, edge+1, false); err != nil {
		return false, err
	}
	if err := setTreeColumn(node, c.right, edge+2, false); err != nil {
		return false, err
	}
	if err := setTreeColumn(node, c.parent, nil, false); err != nil {
		return false, err
	}
	_, err = c.table.UpdateAll(ctx, map[string]any{
		c.parent: nil,
		c.left:   edge + 1,
		c.right:  edge + 2,
	}, map[string]any{c.primaryKey: pkVal})
	if err != nil {
		return false, err
	}
	return true, nil
}

// MoveUp moves node up number positions among its siblings, TreeBehavior::moveUp.
// Returns (false, nil) when number < 1.
func (b *TreeBehavior) MoveUp(ctx context.Context, node any, number int) (bool, error) {
	if number < 1 {
		return false, nil
	}
	return b.moveUp(ctx, node, number, false)
}

// MoveTop moves node to the first position among its siblings,
// TreeBehavior::moveUp($node, true).
func (b *TreeBehavior) MoveTop(ctx context.Context, node any) (bool, error) {
	return b.moveUp(ctx, node, 0, true)
}

func (b *TreeBehavior) moveUp(ctx context.Context, node any, number int, toTop bool) (bool, error) {
	c := b.cfg()
	conn, err := c.table.Connection()
	if err != nil {
		return false, err
	}
	err = conn.Transactional(ctx, func(ctx context.Context) error {
		if err := b.ensureFields(ctx, c, node); err != nil {
			return err
		}
		return b.doMoveUp(ctx, c, node, number, toTop)
	})
	if err != nil {
		return false, err
	}
	return true, nil
}

func (b *TreeBehavior) doMoveUp(ctx context.Context, c treeConfig, node any, number int, toTop bool) error {
	nodeParent, _ := ColumnValue(node, c.parent)
	nodeLeft, _ := intColumn(node, c.left)
	nodeRight, _ := intColumn(node, c.right)
	leftCol := c.table.AliasField(c.left)
	rightCol := c.table.AliasField(c.right)
	parentCol := c.table.AliasField(c.parent)

	var targetNode any
	var err error
	if !toTop {
		targetNode, err = b.applyScopeQuery(c, c.table.FindAny("")).
			Select(c.left, c.right).
			Where(map[string]any{parentCol + " IS": derefOrNil(nodeParent)}).
			Where(database.NewQueryExpression(nil, nil, "AND").Lt(database.NewIdentifierExpression(rightCol), nodeLeft)).
			OrderByDesc(leftCol).
			Offset(number - 1).
			Limit(1).
			First(ctx)
		if err != nil {
			return err
		}
	}
	if targetNode == nil {
		targetNode, err = b.applyScopeQuery(c, c.table.FindAny("")).
			Select(c.left, c.right).
			Where(map[string]any{parentCol + " IS": derefOrNil(nodeParent)}).
			Where(database.NewQueryExpression(nil, nil, "AND").Lt(database.NewIdentifierExpression(rightCol), nodeLeft)).
			OrderByAsc(leftCol).
			Limit(1).
			First(ctx)
		if err != nil {
			return err
		}
		if targetNode == nil {
			return nil
		}
	}

	targetLeft, _ := intColumn(targetNode, c.left)
	edge, err := b.getMax(ctx, c)
	if err != nil {
		return err
	}
	leftBoundary := targetLeft
	rightBoundary := nodeLeft - 1

	nodeToEdge := edge - nodeLeft + 1
	shift := nodeRight - nodeLeft + 1
	nodeToHole := edge - leftBoundary + 1

	if err := b.sync(ctx, c, nodeToEdge, "+", syncBetween, nodeLeft, nodeRight, false); err != nil {
		return err
	}
	if err := b.sync(ctx, c, shift, "+", syncBetween, leftBoundary, rightBoundary, false); err != nil {
		return err
	}
	if err := b.sync(ctx, c, nodeToHole, "-", syncGt, edge, 0, false); err != nil {
		return err
	}

	if err := setTreeColumn(node, c.left, targetLeft, false); err != nil {
		return err
	}
	return setTreeColumn(node, c.right, targetLeft+nodeRight-nodeLeft, false)
}

// MoveDown moves node down number positions among its siblings,
// TreeBehavior::moveDown. Returns (false, nil) when number < 1.
func (b *TreeBehavior) MoveDown(ctx context.Context, node any, number int) (bool, error) {
	if number < 1 {
		return false, nil
	}
	return b.moveDown(ctx, node, number, false)
}

// MoveBottom moves node to the last position among its siblings,
// TreeBehavior::moveDown($node, true).
func (b *TreeBehavior) MoveBottom(ctx context.Context, node any) (bool, error) {
	return b.moveDown(ctx, node, 0, true)
}

func (b *TreeBehavior) moveDown(ctx context.Context, node any, number int, toBottom bool) (bool, error) {
	c := b.cfg()
	conn, err := c.table.Connection()
	if err != nil {
		return false, err
	}
	err = conn.Transactional(ctx, func(ctx context.Context) error {
		if err := b.ensureFields(ctx, c, node); err != nil {
			return err
		}
		return b.doMoveDown(ctx, c, node, number, toBottom)
	})
	if err != nil {
		return false, err
	}
	return true, nil
}

func (b *TreeBehavior) doMoveDown(ctx context.Context, c treeConfig, node any, number int, toBottom bool) error {
	nodeParent, _ := ColumnValue(node, c.parent)
	nodeLeft, _ := intColumn(node, c.left)
	nodeRight, _ := intColumn(node, c.right)
	leftCol := c.table.AliasField(c.left)
	parentCol := c.table.AliasField(c.parent)

	var targetNode any
	var err error
	if !toBottom {
		targetNode, err = b.applyScopeQuery(c, c.table.FindAny("")).
			Select(c.left, c.right).
			Where(map[string]any{parentCol + " IS": derefOrNil(nodeParent)}).
			Where(database.NewQueryExpression(nil, nil, "AND").Gt(database.NewIdentifierExpression(leftCol), nodeRight)).
			OrderByAsc(leftCol).
			Offset(number - 1).
			Limit(1).
			First(ctx)
		if err != nil {
			return err
		}
	}
	if targetNode == nil {
		targetNode, err = b.applyScopeQuery(c, c.table.FindAny("")).
			Select(c.left, c.right).
			Where(map[string]any{parentCol + " IS": derefOrNil(nodeParent)}).
			Where(database.NewQueryExpression(nil, nil, "AND").Gt(database.NewIdentifierExpression(leftCol), nodeRight)).
			OrderByDesc(leftCol).
			Limit(1).
			First(ctx)
		if err != nil {
			return err
		}
		if targetNode == nil {
			return nil
		}
	}

	targetRight, _ := intColumn(targetNode, c.right)
	edge, err := b.getMax(ctx, c)
	if err != nil {
		return err
	}
	leftBoundary := nodeRight + 1
	rightBoundary := targetRight

	nodeToEdge := edge - nodeLeft + 1
	shift := nodeRight - nodeLeft + 1
	nodeToHole := edge - rightBoundary + shift

	if err := b.sync(ctx, c, nodeToEdge, "+", syncBetween, nodeLeft, nodeRight, false); err != nil {
		return err
	}
	if err := b.sync(ctx, c, shift, "-", syncBetween, leftBoundary, rightBoundary, false); err != nil {
		return err
	}
	if err := b.sync(ctx, c, nodeToHole, "-", syncGt, edge, 0, false); err != nil {
		return err
	}

	if err := setTreeColumn(node, c.left, targetRight-(nodeRight-nodeLeft), false); err != nil {
		return err
	}
	return setTreeColumn(node, c.right, targetRight, false)
}

// Recover rebuilds lft, rght (and Level if configured) from the parent column
// hierarchy, TreeBehavior::recover.
func (b *TreeBehavior) Recover(ctx context.Context) error {
	c := b.cfg()
	conn, err := c.table.Connection()
	if err != nil {
		return err
	}
	return conn.Transactional(ctx, func(ctx context.Context) error {
		_, err := b.recoverTree(ctx, c, 1, nil, 0)
		return err
	})
}

func (b *TreeBehavior) recoverTree(ctx context.Context, c treeConfig, lftRght int, parentID any, level int) (int, error) {
	order := c.recoverOrder
	if order == nil {
		order = c.primaryKey
	}
	rows, err := b.applyScopeQuery(c, c.table.FindAny("")).
		Select(c.primaryKey).
		Where(map[string]any{c.table.AliasField(c.parent) + " IS": parentID}).
		OrderBy(order).
		AllRows(ctx)
	if err != nil {
		return 0, err
	}
	for _, row := range rows {
		nodeLft := lftRght
		lftRght++
		lftRght, err = b.recoverTree(ctx, c, lftRght, row[c.primaryKey], level+1)
		if err != nil {
			return 0, err
		}
		fields := map[string]any{
			c.left:  nodeLft,
			c.right: lftRght,
		}
		lftRght++
		if c.level != "" {
			fields[c.level] = level
		}
		if _, err := c.table.UpdateAll(ctx, fields, map[string]any{c.primaryKey: row[c.primaryKey]}); err != nil {
			return 0, err
		}
	}
	return lftRght, nil
}

// GetLevel returns the nesting depth (0 for roots) of an entity or primary key
// id, TreeBehavior::getLevel. Returns (0, false, nil) if the node does not
// exist.
func (b *TreeBehavior) GetLevel(ctx context.Context, entityOrID any) (int, bool, error) {
	c := b.cfg()
	id := entityOrID
	if v, ok := ColumnValue(entityOrID, c.primaryKey); ok {
		id = v
	}
	node, err := c.table.FindAny("").
		Select(c.left, c.right).
		Where(map[string]any{c.table.AliasField(c.primaryKey): id}).
		First(ctx)
	if err != nil {
		return 0, false, err
	}
	if node == nil {
		return 0, false, nil
	}
	l, _ := intColumn(node, c.left)
	r, _ := intColumn(node, c.right)
	count, err := b.applyScopeQuery(c, c.table.FindAny("")).Where(map[string]any{
		c.table.AliasField(c.left) + " <":  l,
		c.table.AliasField(c.right) + " >": r,
	}).Count(ctx)
	if err != nil {
		return 0, false, err
	}
	return count, true, nil
}

func (b *TreeBehavior) getNode(ctx context.Context, c treeConfig, id any) (any, error) {
	fields := []any{c.parent, c.left, c.right}
	if c.level != "" {
		fields = append(fields, c.level)
	}
	node, err := b.applyScopeQuery(c, c.table.FindAny("")).
		Select(fields...).
		Where(map[string]any{c.table.AliasField(c.primaryKey): derefAny(id)}).
		First(ctx)
	if err != nil {
		return nil, err
	}
	if node == nil {
		return nil, &datasource.RecordNotFoundError{Table: c.table.TableName()}
	}
	return node, nil
}

func (b *TreeBehavior) getMax(ctx context.Context, c treeConfig) (int, error) {
	edge, err := b.applyScopeQuery(c, c.table.FindAny("")).
		Select(c.right).
		OrderByDesc(c.table.AliasField(c.right)).
		First(ctx)
	if err != nil || edge == nil {
		return 0, err
	}
	v, _ := intColumn(edge, c.right)
	return v, nil
}

type syncOp int

const (
	syncGte syncOp = iota
	syncGt
	syncBetween
)

func (b *TreeBehavior) sync(ctx context.Context, c treeConfig, shift int, dir string, op syncOp, bound1, bound2 int, mark bool) error {
	for _, col := range []string{c.left, c.right} {
		uq, err := c.table.UpdateQuery(ctx)
		if err != nil {
			return err
		}
		b.applyScopeUpdate(c, uq)
		ident := database.NewIdentifierExpression(col)
		movement := database.NewQueryExpression(nil, uq.TypeMap(), dir).Add(ident, nil).Add(fmt.Sprintf("%d", shift), nil)
		if mark {
			movement = database.NewQueryExpression(nil, uq.TypeMap(), "*").Add(movement, nil).Add("-1", nil)
		}
		uq.Set(col, movement)
		whereExp := database.NewQueryExpression(nil, uq.TypeMap(), "AND")
		switch op {
		case syncGte:
			whereExp.Gte(ident, bound1)
		case syncGt:
			whereExp.Gt(ident, bound1)
		default:
			whereExp.Between(ident, bound1, bound2)
		}
		uq.Where(whereExp)
		if _, err := uq.Execute(ctx); err != nil {
			return err
		}
	}
	return nil
}

func (b *TreeBehavior) ensureFields(ctx context.Context, c treeConfig, entity any) error {
	l, lok := intColumn(entity, c.left)
	r, rok := intColumn(entity, c.right)
	if lok && rok && l != 0 && r != 0 {
		return nil
	}
	pkVal, _ := ColumnValue(entity, c.primaryKey)
	fresh, err := c.table.GetAny(ctx, derefAny(pkVal))
	if err != nil {
		return err
	}
	fl, _ := intColumn(fresh, c.left)
	fr, _ := intColumn(fresh, c.right)
	if err := setTreeColumn(entity, c.left, fl, false); err != nil {
		return err
	}
	return setTreeColumn(entity, c.right, fr, false)
}

func (b *TreeBehavior) applyScopeQuery(c treeConfig, q AnyQuery) AnyQuery {
	if c.scope == nil {
		return q
	}
	switch s := c.scope.(type) {
	case TreeScopeFunc:
		s(func(cond any, types ...map[string]string) { q.Where(cond, types...) })
	case func(AnyQuery) AnyQuery:
		return s(q)
	default:
		q.Where(s)
	}
	return q
}

func (b *TreeBehavior) applyScopeUpdate(c treeConfig, q *database.UpdateQuery) {
	if c.scope == nil {
		return
	}
	switch s := c.scope.(type) {
	case TreeScopeFunc:
		s(func(cond any, types ...map[string]string) { q.Where(cond, types...) })
	case func(AnyQuery) AnyQuery:
		// Select-only callable scope cannot run against UpdateQuery.
	default:
		q.Where(s)
	}
}

func (b *TreeBehavior) applyScopeDelete(c treeConfig, q *database.DeleteQuery) {
	if c.scope == nil {
		return
	}
	switch s := c.scope.(type) {
	case TreeScopeFunc:
		s(func(cond any, types ...map[string]string) { q.Where(cond, types...) })
	case func(AnyQuery) AnyQuery:
		// Select-only callable scope cannot run against DeleteQuery.
	default:
		q.Where(s)
	}
}

func setTreeColumn(entity any, column string, value any, dirty bool) error {
	if err := SetColumnValue(entity, column, value); err != nil {
		return err
	}
	if d, ok := entity.(DirtyTracker); ok {
		d.SetDirty(column, dirty)
	}
	return nil
}

func intColumn(entity any, column string) (int, bool) {
	v, ok := ColumnValue(entity, column)
	if !ok || v == nil {
		return 0, false
	}
	rv := reflect.ValueOf(v)
	if rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return 0, false
		}
		rv = rv.Elem()
	}
	switch rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return int(rv.Int()), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		u := rv.Uint()
		if u > math.MaxInt {
			return 0, false
		}
		return int(u), true
	}
	return 0, false
}

func hasTreeValue(v any) bool {
	if v == nil {
		return false
	}
	rv := reflect.ValueOf(v)
	if rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return false
		}
		rv = rv.Elem()
	}
	return !rv.IsZero()
}

func derefAny(v any) any {
	if v == nil {
		return nil
	}
	rv := reflect.ValueOf(v)
	if rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return nil
		}
		return rv.Elem().Interface()
	}
	return v
}

func derefOrNil(v any) any {
	return derefAny(v)
}
