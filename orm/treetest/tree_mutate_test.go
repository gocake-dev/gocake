package treetest

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// Ports: ORM/Behavior/TreeBehaviorTest::testAddOrphan, ORM/Behavior/TreeBehaviorTest::testAddMiddle, ORM/Behavior/TreeBehaviorTest::testAddLeaf, ORM/Behavior/TreeBehaviorTest::testAddRoot
// Saving new orphan, root, middle, and leaf nodes computes their lft/rght
// bounds and shifts surrounding nodes appropriately.
func TestTreeAddNodes(t *testing.T) {
	t.Run("AddOrphan", func(t *testing.T) {
		testdb.Run(t, func(t *testing.T, kind, dsn string) {
			ctx := context.Background()
			table, tree, _ := seedNumberTrees(t, kind, dsn)
			e := &numberTree{Name: "New Orphan"}
			if ok, err := table.Save(ctx, e); err != nil || !ok {
				t.Fatalf("Save = (%v, %v)", ok, err)
			}
			if *e.Lft != 23 || *e.Rght != 24 {
				t.Errorf("e = (%d, %d), want (23, 24)", *e.Lft, *e.Rght)
			}
			assertMpttValues(t, []string{
				" 1:20 -  1:electronics",
				"_ 2: 9 -  2:televisions",
				"__ 3: 4 -  3:tube",
				"__ 5: 6 -  4:lcd",
				"__ 7: 8 -  5:plasma",
				"_10:19 -  6:portable",
				"__11:14 -  7:mp3",
				"___12:13 -  8:flash",
				"__15:16 -  9:cd",
				"__17:18 - 10:radios",
				"21:22 - 11:alien hardware",
				"23:24 - 12:New Orphan",
			}, table, tree)
		})
	})

	t.Run("AddMiddle", func(t *testing.T) {
		testdb.Run(t, func(t *testing.T, kind, dsn string) {
			ctx := context.Background()
			table, tree, _ := seedNumberTrees(t, kind, dsn)
			e := &numberTree{Name: "laptops", ParentID: intp(1)}
			if ok, err := table.Save(ctx, e); err != nil || !ok {
				t.Fatalf("Save = (%v, %v)", ok, err)
			}
			if *e.Lft != 20 || *e.Rght != 21 {
				t.Errorf("e = (%d, %d), want (20, 21)", *e.Lft, *e.Rght)
			}
			assertMpttValues(t, []string{
				" 1:22 -  1:electronics",
				"_ 2: 9 -  2:televisions",
				"__ 3: 4 -  3:tube",
				"__ 5: 6 -  4:lcd",
				"__ 7: 8 -  5:plasma",
				"_10:19 -  6:portable",
				"__11:14 -  7:mp3",
				"___12:13 -  8:flash",
				"__15:16 -  9:cd",
				"__17:18 - 10:radios",
				"_20:21 - 12:laptops",
				"23:24 - 11:alien hardware",
			}, table, tree)
		})
	})

	t.Run("AddLeaf", func(t *testing.T) {
		testdb.Run(t, func(t *testing.T, kind, dsn string) {
			ctx := context.Background()
			table, tree, _ := seedNumberTrees(t, kind, dsn)
			e := &numberTree{Name: "laptops", ParentID: intp(2)}
			if ok, err := table.Save(ctx, e); err != nil || !ok {
				t.Fatalf("Save = (%v, %v)", ok, err)
			}
			if *e.Lft != 9 || *e.Rght != 10 {
				t.Errorf("e = (%d, %d), want (9, 10)", *e.Lft, *e.Rght)
			}
			assertMpttValues(t, []string{
				" 1:22 -  1:electronics",
				"_ 2:11 -  2:televisions",
				"__ 3: 4 -  3:tube",
				"__ 5: 6 -  4:lcd",
				"__ 7: 8 -  5:plasma",
				"__ 9:10 - 12:laptops",
				"_12:21 -  6:portable",
				"__13:16 -  7:mp3",
				"___14:15 -  8:flash",
				"__17:18 -  9:cd",
				"__19:20 - 10:radios",
				"23:24 - 11:alien hardware",
			}, table, tree)
		})
	})

	t.Run("AddRoot", func(t *testing.T) {
		testdb.Run(t, func(t *testing.T, kind, dsn string) {
			ctx := context.Background()
			table, tree, _ := seedNumberTrees(t, kind, dsn)
			alien, err := table.Find().Where(map[string]any{"name": "alien hardware"}).First(ctx)
			if err != nil || alien == nil {
				t.Fatalf("Find(alien): %v", err)
			}
			if ok, err := table.Save(ctx, &numberTree{Name: "plasma rifle", ParentID: intp(alien.ID)}); err != nil || !ok {
				t.Fatalf("Save(plasma rifle) = (%v, %v)", ok, err)
			}
			carp := &numberTree{Name: "carpentry"}
			if ok, err := table.Save(ctx, carp); err != nil || !ok {
				t.Fatalf("Save(carpentry) = (%v, %v)", ok, err)
			}
			if *carp.Lft != 25 || *carp.Rght != 26 {
				t.Errorf("carp = (%d, %d), want (25, 26)", *carp.Lft, *carp.Rght)
			}
			assertMpttValues(t, []string{
				" 1:20 -  1:electronics",
				"_ 2: 9 -  2:televisions",
				"__ 3: 4 -  3:tube",
				"__ 5: 6 -  4:lcd",
				"__ 7: 8 -  5:plasma",
				"_10:19 -  6:portable",
				"__11:14 -  7:mp3",
				"___12:13 -  8:flash",
				"__15:16 -  9:cd",
				"__17:18 - 10:radios",
				"21:24 - 11:alien hardware",
				"_22:23 - 12:plasma rifle",
				"25:26 - 13:carpentry",
			}, table, tree)
		})
	})
}

// Ports: ORM/Behavior/TreeBehaviorTest::testReParentSelf, ORM/Behavior/TreeBehaviorTest::testReParentSelfNewEntity, ORM/Behavior/TreeBehaviorTest::testReparentCycle
// Setting a node's parent to itself (existing or new) or to one of its own
// descendants returns ErrTree and leaves the tree intact.
func TestTreeReParentErrors(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		table, _, _ := seedNumberTrees(t, kind, dsn)

		// Existing entity self-parent.
		n1, _ := table.Get(ctx, 1)
		n1.ParentID = intp(1)
		n1.SetDirty("parent_id", true)
		if _, err := table.Save(ctx, n1); !errors.Is(err, orm.ErrTree) || !strings.Contains(err.Error(), "cannot set a node's parent as itself") {
			t.Errorf("self-parent existing err = %v", err)
		}

		// New entity self-parent.
		fresh := &numberTree{ID: 99, Name: "root", ParentID: intp(99)}
		if _, err := table.Save(ctx, fresh); !errors.Is(err, orm.ErrTree) || !strings.Contains(err.Error(), "cannot set a node's parent as itself") {
			t.Errorf("self-parent new err = %v", err)
		}

		// Cycle: node 2 -> descendant 5.
		n2, _ := table.Get(ctx, 2)
		n2.ParentID = intp(5)
		n2.SetDirty("parent_id", true)
		if _, err := table.Save(ctx, n2); !errors.Is(err, orm.ErrTree) || !strings.Contains(err.Error(), "cannot use node `5` as parent for entity `2`") {
			t.Errorf("cycle err = %v", err)
		}
	})
}

// Ports: ORM/Behavior/TreeBehaviorTest::testReParentSubTreeRight, ORM/Behavior/TreeBehaviorTest::testReParentSubTreeLeft, ORM/Behavior/TreeBehaviorTest::testReParentLeafLeft, ORM/Behavior/TreeBehaviorTest::testReParentLeafRight, ORM/Behavior/TreeBehaviorTest::testReParentNoTreeColumns
// Re-parenting subtrees and leaves left or right (with or without lft/rght
// loaded) keeps the entire nested set consistent.
func TestTreeReParent(t *testing.T) {
	t.Run("SubTreeRight", func(t *testing.T) {
		testdb.Run(t, func(t *testing.T, kind, dsn string) {
			ctx := context.Background()
			table, tree, _ := seedNumberTrees(t, kind, dsn)
			e, _ := table.Get(ctx, 2)
			e.ParentID = intp(6)
			e.SetDirty("parent_id", true)
			if ok, err := table.Save(ctx, e); err != nil || !ok {
				t.Fatalf("Save = (%v, %v)", ok, err)
			}
			if *e.Lft != 11 || *e.Rght != 18 {
				t.Errorf("e = (%d, %d), want (11, 18)", *e.Lft, *e.Rght)
			}
			assertMpttValues(t, []string{
				" 1:20 -  1:electronics",
				"_ 2:19 -  6:portable",
				"__ 3: 6 -  7:mp3",
				"___ 4: 5 -  8:flash",
				"__ 7: 8 -  9:cd",
				"__ 9:10 - 10:radios",
				"__11:18 -  2:televisions",
				"___12:13 -  3:tube",
				"___14:15 -  4:lcd",
				"___16:17 -  5:plasma",
				"21:22 - 11:alien hardware",
			}, table, tree)
		})
	})

	t.Run("SubTreeLeft", func(t *testing.T) {
		testdb.Run(t, func(t *testing.T, kind, dsn string) {
			ctx := context.Background()
			table, tree, _ := seedNumberTrees(t, kind, dsn)
			e, _ := table.Get(ctx, 6)
			e.ParentID = intp(2)
			e.SetDirty("parent_id", true)
			if ok, err := table.Save(ctx, e); err != nil || !ok {
				t.Fatalf("Save = (%v, %v)", ok, err)
			}
			if *e.Lft != 9 || *e.Rght != 18 {
				t.Errorf("e = (%d, %d), want (9, 18)", *e.Lft, *e.Rght)
			}
			assertMpttValues(t, []string{
				" 1:20 -  1:electronics",
				"_ 2:19 -  2:televisions",
				"__ 3: 4 -  3:tube",
				"__ 5: 6 -  4:lcd",
				"__ 7: 8 -  5:plasma",
				"__ 9:18 -  6:portable",
				"___10:13 -  7:mp3",
				"____11:12 -  8:flash",
				"___14:15 -  9:cd",
				"___16:17 - 10:radios",
				"21:22 - 11:alien hardware",
			}, table, tree)
		})
	})

	t.Run("LeafLeft", func(t *testing.T) {
		testdb.Run(t, func(t *testing.T, kind, dsn string) {
			ctx := context.Background()
			table, tree, _ := seedNumberTrees(t, kind, dsn)
			e, _ := table.Get(ctx, 10)
			e.ParentID = intp(2)
			e.SetDirty("parent_id", true)
			if ok, err := table.Save(ctx, e); err != nil || !ok {
				t.Fatalf("Save = (%v, %v)", ok, err)
			}
			if *e.Lft != 9 || *e.Rght != 10 {
				t.Errorf("e = (%d, %d), want (9, 10)", *e.Lft, *e.Rght)
			}
			assertMpttValues(t, []string{
				" 1:20 -  1:electronics",
				"_ 2:11 -  2:televisions",
				"__ 3: 4 -  3:tube",
				"__ 5: 6 -  4:lcd",
				"__ 7: 8 -  5:plasma",
				"__ 9:10 - 10:radios",
				"_12:19 -  6:portable",
				"__13:16 -  7:mp3",
				"___14:15 -  8:flash",
				"__17:18 -  9:cd",
				"21:22 - 11:alien hardware",
			}, table, tree)
		})
	})

	t.Run("LeafRight", func(t *testing.T) {
		testdb.Run(t, func(t *testing.T, kind, dsn string) {
			ctx := context.Background()
			table, tree, _ := seedNumberTrees(t, kind, dsn)
			e, _ := table.Get(ctx, 5)
			e.ParentID = intp(6)
			e.SetDirty("parent_id", true)
			if ok, err := table.Save(ctx, e); err != nil || !ok {
				t.Fatalf("Save = (%v, %v)", ok, err)
			}
			if *e.Lft != 17 || *e.Rght != 18 {
				t.Errorf("e = (%d, %d), want (17, 18)", *e.Lft, *e.Rght)
			}
			assertMpttValues(t, []string{
				" 1:20 -  1:electronics",
				"_ 2: 7 -  2:televisions",
				"__ 3: 4 -  3:tube",
				"__ 5: 6 -  4:lcd",
				"_ 8:19 -  6:portable",
				"__ 9:12 -  7:mp3",
				"___10:11 -  8:flash",
				"__13:14 -  9:cd",
				"__15:16 - 10:radios",
				"__17:18 -  5:plasma",
				"21:22 - 11:alien hardware",
			}, table, tree)
		})
	})

	t.Run("NoTreeColumns", func(t *testing.T) {
		testdb.Run(t, func(t *testing.T, kind, dsn string) {
			ctx := context.Background()
			table, tree, _ := seedNumberTrees(t, kind, dsn)
			e, _ := table.Get(ctx, 6)
			e.Lft = nil
			e.Rght = nil
			e.ParentID = intp(2)
			e.SetDirty("parent_id", true)
			if ok, err := table.Save(ctx, e); err != nil || !ok {
				t.Fatalf("Save = (%v, %v)", ok, err)
			}
			if *e.Lft != 9 || *e.Rght != 18 {
				t.Errorf("e = (%d, %d), want (9, 18)", *e.Lft, *e.Rght)
			}
			assertMpttValues(t, []string{
				" 1:20 -  1:electronics",
				"_ 2:19 -  2:televisions",
				"__ 3: 4 -  3:tube",
				"__ 5: 6 -  4:lcd",
				"__ 7: 8 -  5:plasma",
				"__ 9:18 -  6:portable",
				"___10:13 -  7:mp3",
				"____11:12 -  8:flash",
				"___14:15 -  9:cd",
				"___16:17 - 10:radios",
				"21:22 - 11:alien hardware",
			}, table, tree)
		})
	})
}

// Ports: ORM/Behavior/TreeBehaviorTest::testRootingSubTree, ORM/Behavior/TreeBehaviorTest::testRootingNoTreeColumns
// Setting parent_id to nil moves a subtree to the end as a new root, whether
// or not lft/rght are present on the entity.
func TestTreeRootingSubTree(t *testing.T) {
	for _, clearCols := range []bool{false, true} {
		name := "WithCols"
		if clearCols {
			name = "NoTreeCols"
		}
		t.Run(name, func(t *testing.T) {
			testdb.Run(t, func(t *testing.T, kind, dsn string) {
				ctx := context.Background()
				table, tree, _ := seedNumberTrees(t, kind, dsn)
				e, _ := table.Get(ctx, 2)
				if clearCols {
					e.Lft = nil
					e.Rght = nil
				}
				e.ParentID = nil
				e.SetDirty("parent_id", true)
				if ok, err := table.Save(ctx, e); err != nil || !ok {
					t.Fatalf("Save = (%v, %v)", ok, err)
				}
				if *e.Lft != 15 || *e.Rght != 22 {
					t.Errorf("e = (%d, %d), want (15, 22)", *e.Lft, *e.Rght)
				}
				assertMpttValues(t, []string{
					" 1:12 -  1:electronics",
					"_ 2:11 -  6:portable",
					"__ 3: 6 -  7:mp3",
					"___ 4: 5 -  8:flash",
					"__ 7: 8 -  9:cd",
					"__ 9:10 - 10:radios",
					"13:14 - 11:alien hardware",
					"15:22 -  2:televisions",
					"_16:17 -  3:tube",
					"_18:19 -  4:lcd",
					"_20:21 -  5:plasma",
				}, table, tree)
			})
		})
	}
}

// Ports: ORM/Behavior/TreeBehaviorTest::testDeleteLeaf, ORM/Behavior/TreeBehaviorTest::testDeleteSubTree, ORM/Behavior/TreeBehaviorTest::testDeleteSubTreeScopedTree, ORM/Behavior/TreeBehaviorTest::testDeleteSubTreeWithCallbacks, ORM/Behavior/TreeBehaviorTest::testDeleteRoot, ORM/Behavior/TreeBehaviorTest::testDeleteRootNoTreeColumns
// Deleting leaves, subtrees (scoped or with cascadeCallbacks), and roots
// removes descendants and closes MPTT gaps.
func TestTreeDelete(t *testing.T) {
	t.Run("DeleteLeaf", func(t *testing.T) {
		testdb.Run(t, func(t *testing.T, kind, dsn string) {
			ctx := context.Background()
			table, tree, _ := seedNumberTrees(t, kind, dsn)
			e, _ := table.Get(ctx, 4)
			if ok, err := table.Delete(ctx, e); err != nil || !ok {
				t.Fatalf("Delete(4) = (%v, %v)", ok, err)
			}
			assertMpttValues(t, []string{
				" 1:18 -  1:electronics",
				"_ 2: 7 -  2:televisions",
				"__ 3: 4 -  3:tube",
				"__ 5: 6 -  5:plasma",
				"_ 8:17 -  6:portable",
				"__ 9:12 -  7:mp3",
				"___10:11 -  8:flash",
				"__13:14 -  9:cd",
				"__15:16 - 10:radios",
				"19:20 - 11:alien hardware",
			}, table, tree)
		})
	})

	t.Run("DeleteSubTree", func(t *testing.T) {
		testdb.Run(t, func(t *testing.T, kind, dsn string) {
			ctx := context.Background()
			table, tree, _ := seedNumberTrees(t, kind, dsn)
			e, _ := table.Get(ctx, 6)
			if ok, err := table.Delete(ctx, e); err != nil || !ok {
				t.Fatalf("Delete(6) = (%v, %v)", ok, err)
			}
			assertMpttValues(t, []string{
				" 1:10 -  1:electronics",
				"_ 2: 9 -  2:televisions",
				"__ 3: 4 -  3:tube",
				"__ 5: 6 -  4:lcd",
				"__ 7: 8 -  5:plasma",
				"11:12 - 11:alien hardware",
			}, table, tree)
		})
	})

	t.Run("DeleteSubTreeScoped", func(t *testing.T) {
		testdb.Run(t, func(t *testing.T, kind, dsn string) {
			ctx := context.Background()
			menu, tree, _ := seedMenuLinkTrees(t, kind, dsn, map[string]any{"menu": "main-menu"})
			e, _ := menu.Get(ctx, 3)
			if ok, err := menu.Delete(ctx, e); err != nil || !ok {
				t.Fatalf("Delete(3) = (%v, %v)", ok, err)
			}
			assertMpttValues(t, []string{
				" 1: 4 -  1:Link 1",
				"_ 2: 3 -  2:Link 2",
				" 5: 8 -  6:Link 6",
				"_ 6: 7 -  7:Link 7",
				" 9:10 -  8:Link 8",
			}, menu, tree)

			tree.SetScope(map[string]any{"menu": "categories"})
			assertMpttValues(t, []string{
				" 1:10 -  9:electronics",
				"_ 2: 9 - 10:televisions",
				"__ 3: 4 - 11:tube",
				"__ 5: 8 - 12:lcd",
				"___ 6: 7 - 13:plasma",
				"11:20 - 14:portable",
				"_12:15 - 15:mp3",
				"__13:14 - 16:flash",
				"_16:17 - 17:cd",
				"_18:19 - 18:radios",
			}, menu, tree)
		})
	})

	t.Run("DeleteSubTreeWithCallbacks", func(t *testing.T) {
		testdb.Run(t, func(t *testing.T, kind, dsn string) {
			ctx := context.Background()
			table, tree, name := seedNumberTrees(t, kind, dsn)
			articles := orm.NewTable[numberTreeArticle](orm.TableConfig{
				Alias:      "NumberTreesArticles",
				Table:      "number_trees_articles",
				Connection: name,
			})
			art := &numberTreeArticle{NumberTreeID: 7, Title: "New Article", Body: "New Article Body", Published: "Y"}
			if ok, err := articles.Save(ctx, art); err != nil || !ok {
				t.Fatalf("Save(article) = (%v, %v)", ok, err)
			}
			orm.AddHasMany(table, "NumberTreesArticles", articles, orm.HasManyConfig{
				ForeignKey:       []string{"number_tree_id"},
				Dependent:        true,
				CascadeCallbacks: true,
			})
			tree.SetCascadeCallbacks(true)

			e, _ := table.Get(ctx, 6)
			if ok, err := table.Delete(ctx, e); err != nil || !ok {
				t.Fatalf("Delete(6) = (%v, %v)", ok, err)
			}
			assertMpttValues(t, []string{
				" 1:12 -  1:electronics",
				"_ 2: 9 -  2:televisions",
				"__ 3: 4 -  3:tube",
				"__ 5: 6 -  4:lcd",
				"__ 7: 8 -  5:plasma",
				"13:14 - 11:alien hardware",
			}, table, tree)
			count, err := articles.Find().Where(map[string]any{"number_tree_id": 7}).Count(ctx)
			if err != nil || count != 0 {
				t.Errorf("articles count = (%d, %v), want 0", count, err)
			}
		})
	})

	for _, clearCols := range []bool{false, true} {
		name := "DeleteRoot"
		if clearCols {
			name = "DeleteRootNoTreeCols"
		}
		t.Run(name, func(t *testing.T) {
			testdb.Run(t, func(t *testing.T, kind, dsn string) {
				ctx := context.Background()
				table, tree, _ := seedNumberTrees(t, kind, dsn)
				e, _ := table.Get(ctx, 1)
				if clearCols {
					e.Lft = nil
					e.Rght = nil
				}
				if ok, err := table.Delete(ctx, e); err != nil || !ok {
					t.Fatalf("Delete(1) = (%v, %v)", ok, err)
				}
				assertMpttValues(t, []string{
					" 1: 2 - 11:alien hardware",
				}, table, tree)
			})
		})
	}
}

// Ports: ORM/Behavior/TreeBehaviorTest::testRemoveFromLeafFromTree, ORM/Behavior/TreeBehaviorTest::testRemoveMiddleNodeFromTree, ORM/Behavior/TreeBehaviorTest::testRemoveRootFromTree
// RemoveFromTree repositions a leaf, middle, or root node as a new root at the
// end of the tree while promoting its direct children up one level.
func TestTreeRemoveFromTree(t *testing.T) {
	t.Run("Leaf", func(t *testing.T) {
		testdb.Run(t, func(t *testing.T, kind, dsn string) {
			ctx := context.Background()
			table, tree, _ := seedNumberTrees(t, kind, dsn)
			e, _ := table.Get(ctx, 10)
			if ok, err := tree.RemoveFromTree(ctx, e); err != nil || !ok {
				t.Fatalf("RemoveFromTree(10) = (%v, %v)", ok, err)
			}
			if *e.Lft != 21 || *e.Rght != 22 || e.ParentID != nil {
				t.Errorf("e = (%d, %d, %v), want (21, 22, nil)", *e.Lft, *e.Rght, e.ParentID)
			}
			assertMpttValues(t, []string{
				" 1:18 -  1:electronics",
				"_ 2: 9 -  2:televisions",
				"__ 3: 4 -  3:tube",
				"__ 5: 6 -  4:lcd",
				"__ 7: 8 -  5:plasma",
				"_10:17 -  6:portable",
				"__11:14 -  7:mp3",
				"___12:13 -  8:flash",
				"__15:16 -  9:cd",
				"19:20 - 11:alien hardware",
				"21:22 - 10:radios",
			}, table, tree)
		})
	})

	t.Run("Middle", func(t *testing.T) {
		testdb.Run(t, func(t *testing.T, kind, dsn string) {
			ctx := context.Background()
			table, tree, _ := seedNumberTrees(t, kind, dsn)
			e, _ := table.Get(ctx, 6)
			if ok, err := tree.RemoveFromTree(ctx, e); err != nil || !ok {
				t.Fatalf("RemoveFromTree(6) = (%v, %v)", ok, err)
			}
			if *e.Lft != 21 || *e.Rght != 22 || e.ParentID != nil {
				t.Errorf("e = (%d, %d, %v), want (21, 22, nil)", *e.Lft, *e.Rght, e.ParentID)
			}
			assertMpttValues(t, []string{
				" 1:18 -  1:electronics",
				"_ 2: 9 -  2:televisions",
				"__ 3: 4 -  3:tube",
				"__ 5: 6 -  4:lcd",
				"__ 7: 8 -  5:plasma",
				"_10:13 -  7:mp3",
				"__11:12 -  8:flash",
				"_14:15 -  9:cd",
				"_16:17 - 10:radios",
				"19:20 - 11:alien hardware",
				"21:22 -  6:portable",
			}, table, tree)
		})
	})

	t.Run("Root", func(t *testing.T) {
		testdb.Run(t, func(t *testing.T, kind, dsn string) {
			ctx := context.Background()
			table, tree, _ := seedNumberTrees(t, kind, dsn)
			e, _ := table.Get(ctx, 1)
			if ok, err := tree.RemoveFromTree(ctx, e); err != nil || !ok {
				t.Fatalf("RemoveFromTree(1) = (%v, %v)", ok, err)
			}
			if *e.Lft != 21 || *e.Rght != 22 || e.ParentID != nil {
				t.Errorf("e = (%d, %d, %v), want (21, 22, nil)", *e.Lft, *e.Rght, e.ParentID)
			}
			assertMpttValues(t, []string{
				" 1: 8 -  2:televisions",
				"_ 2: 3 -  3:tube",
				"_ 4: 5 -  4:lcd",
				"_ 6: 7 -  5:plasma",
				" 9:18 -  6:portable",
				"_10:13 -  7:mp3",
				"__11:12 -  8:flash",
				"_14:15 -  9:cd",
				"_16:17 - 10:radios",
				"19:20 - 11:alien hardware",
				"21:22 -  1:electronics",
			}, table, tree)
		})
	})
}
