package middlewaretest

import (
	"errors"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/core"
)

type sampleMW struct{ tag string }

func (m *sampleMW) Process(req *cakehttp.ServerRequest, next cakehttp.Handler) (*cakehttp.Response, error) {
	return next.Handle(req)
}

type dumbMW struct{}

func (*dumbMW) Process(req *cakehttp.ServerRequest, next cakehttp.Handler) (*cakehttp.Response, error) {
	return next.Handle(req)
}

func tagMW(label string) cakehttp.Middleware {
	return cakehttp.MiddlewareFunc(func(req *cakehttp.ServerRequest, next cakehttp.Handler) (*cakehttp.Response, error) {
		return next.Handle(req.WithAttribute("tag", label))
	})
}

// Ports: Http/MiddlewareQueueTest::testGet, Http/MiddlewareQueueTest::testGetException, Http/MiddlewareQueueTest::testAddingPrependingUsingString, Http/MiddlewareQueueTest::testAddingPrependingUsingArray, Http/MiddlewareQueueTest::testDIContainer, Http/MiddlewareQueueTest::testDIContainerNotResolvable
func TestMiddlewareQueueResolutionAndIteration(t *testing.T) {
	cakehttp.RegisterMiddlewareFactory("Sample", func() cakehttp.Middleware { return &sampleMW{tag: "sample"} })
	cakehttp.RegisterMiddlewareFactory("SampleMiddleware", func() cakehttp.Middleware { return &sampleMW{tag: "full"} })
	cakehttp.RegisterMiddlewareFactory("DumbMiddleware", func() cakehttp.Middleware { return &dumbMW{} })
	t.Cleanup(func() {
		cakehttp.RegisterMiddlewareFactory("Sample", nil)
		cakehttp.RegisterMiddlewareFactory("SampleMiddleware", nil)
		cakehttp.RegisterMiddlewareFactory("DumbMiddleware", nil)
	})

	// testGet / testGetException
	qEmpty := cakehttp.NewMiddlewareQueue()
	if _, err := qEmpty.Current(); !errors.Is(err, cakehttp.ErrQueueOutOfBounds) {
		t.Fatalf("expected ErrQueueOutOfBounds, got %v", err)
	}
	one := &sampleMW{tag: "one"}
	qEmpty.Add(one)
	got, err := qEmpty.Current()
	if err != nil || got != one {
		t.Fatalf("Current() = %v, %v", got, err)
	}

	// testAddingPrependingUsingString
	qStr := cakehttp.NewMiddlewareQueue().AddNamed("Sample").PrependNamed("SampleMiddleware")
	cur, err := qStr.Current()
	if err != nil {
		t.Fatalf("Current named: %v", err)
	}
	if _, ok := cur.(*sampleMW); !ok {
		t.Fatalf("expected *sampleMW, got %T", cur)
	}
	qStr.Next()
	cur2, err := qStr.Current()
	if err != nil {
		t.Fatalf("Current second named: %v", err)
	}
	if _, ok := cur2.(*sampleMW); !ok {
		t.Fatalf("expected *sampleMW, got %T", cur2)
	}

	// testAddingPrependingUsingArray
	qArr := cakehttp.NewMiddlewareQueue().Add(one).PrependNamed("SampleMiddleware")
	first, err := qArr.Current()
	if err != nil {
		t.Fatalf("Current array: %v", err)
	}
	if _, ok := first.(*sampleMW); !ok {
		t.Fatalf("expected *sampleMW first, got %T", first)
	}
	qArr.Next()
	second, err := qArr.Current()
	if err != nil || second != one {
		t.Fatalf("second = %v, %v", second, err)
	}

	// testDIContainer
	container := core.NewContainer(core.NewConfigure())
	diMW := &sampleMW{tag: "di"}
	container.Add("SampleMiddleware", diMW)
	qDI := cakehttp.NewMiddlewareQueueWithContainer(container).AddNamed("SampleMiddleware")
	resolved, err := qDI.Current()
	if err != nil || resolved != diMW {
		t.Fatalf("DI resolve = %v, %v; want %v", resolved, err, diMW)
	}

	// testDIContainerNotResolvable
	qMissing := cakehttp.NewMiddlewareQueueWithContainer(core.NewContainer(core.NewConfigure())).AddNamed("UnresolvableMiddleware")
	if _, err := qMissing.Current(); !errors.Is(err, cakehttp.ErrMiddlewareNotFound) {
		t.Fatalf("expected ErrMiddlewareNotFound, got %v", err)
	}
}

// Ports: Http/MiddlewareQueueTest::testInsertAt, Http/MiddlewareQueueTest::testInsertAtOutOfBounds, Http/MiddlewareQueueTest::testInsertAtNegative
func TestMiddlewareQueueInsertAt(t *testing.T) {
	one, two, three := tagMW("1"), tagMW("2"), tagMW("3")
	four := &sampleMW{tag: "4"}

	q := cakehttp.NewMiddlewareQueue().Add(one).Add(two).InsertAt(0, three).InsertAt(2, four)
	all := q.All()
	if len(all) != 4 {
		t.Fatalf("len = %d", len(all))
	}
	if _, ok := all[2].(*sampleMW); !ok {
		t.Fatalf("index 2 = %T, want *sampleMW", all[2])
	}

	q2 := cakehttp.NewMiddlewareQueue().Add(one).Add(two).InsertAt(1, four)
	if q2.All()[1] != four {
		t.Fatal("InsertAt(1) failed")
	}

	// testInsertAtOutOfBounds
	qOOB := cakehttp.NewMiddlewareQueue().Add(one).InsertAt(99, four)
	if qOOB.Count() != 2 || qOOB.All()[1] != four {
		t.Fatal("InsertAt(99) should append")
	}

	// testInsertAtNegative
	d := &dumbMW{}
	qNeg := cakehttp.NewMiddlewareQueue().Add(d).InsertAt(-1, four).InsertAt(-1, one)
	negAll := qNeg.All()
	if len(negAll) != 3 || negAll[0] != four || negAll[2] != d {
		t.Fatalf("InsertAt(-1) order = %#v", negAll)
	}
}

// Ports: Http/MiddlewareQueueTest::testInsertBefore, Http/MiddlewareQueueTest::testInsertBeforeInvalid, Http/MiddlewareQueueTest::testInsertAfter, Http/MiddlewareQueueTest::testInsertBeforeAfterSkipsNonMatchingStrings, Http/MiddlewareQueueTest::testInsertAfterInvalid
func TestMiddlewareQueueInsertBeforeAfter(t *testing.T) {
	cakehttp.RegisterMiddlewareFactory("Sample", func() cakehttp.Middleware { return &sampleMW{tag: "s"} })
	cakehttp.RegisterMiddlewareFactory("DumbMiddleware", func() cakehttp.Middleware { return &dumbMW{} })
	t.Cleanup(func() {
		cakehttp.RegisterMiddlewareFactory("Sample", nil)
		cakehttp.RegisterMiddlewareFactory("DumbMiddleware", nil)
	})

	one := tagMW("1")
	two := &sampleMW{tag: "2"}
	three := tagMW("3")
	four := &dumbMW{}

	q := cakehttp.NewMiddlewareQueue().Add(one).Add(two)
	if err := q.InsertBefore(&sampleMW{}, three); err != nil {
		t.Fatalf("InsertBefore 1: %v", err)
	}
	if err := q.InsertBefore(&sampleMW{}, four); err != nil {
		t.Fatalf("InsertBefore 2: %v", err)
	}
	all := q.All()
	if len(all) != 4 || all[2] != four || all[3] != two {
		t.Fatalf("InsertBefore order wrong: %#v", all)
	}

	// testInsertBeforeInvalid
	if err := q.InsertBefore("InvalidClassName", three); !errors.Is(err, cakehttp.ErrMiddlewareNotFound) {
		t.Fatalf("expected ErrMiddlewareNotFound, got %v", err)
	}

	// testInsertAfter
	qAfter := cakehttp.NewMiddlewareQueue().Add(two).Add(one).InsertAfter(&sampleMW{}, three).InsertAfter(&sampleMW{}, four)
	afterAll := qAfter.All()
	if len(afterAll) != 4 || afterAll[0] != two || afterAll[1] != four {
		t.Fatalf("InsertAfter order wrong: %#v", afterAll)
	}

	// testInsertAfter string name
	qAfterStr := cakehttp.NewMiddlewareQueue().AddNamed("Sample").Add(one).InsertAfter("Sample", four)
	if qAfterStr.Count() != 3 || qAfterStr.All()[1] != four {
		t.Fatal("InsertAfter named failed")
	}

	// testInsertBeforeAfterSkipsNonMatchingStrings
	qSkip := cakehttp.NewMiddlewareQueue().AddNamed("DumbMiddleware").Add(two)
	if err := qSkip.InsertBefore(&sampleMW{}, three); err != nil {
		t.Fatalf("InsertBefore skip string: %v", err)
	}
	qSkip.InsertAfter(&sampleMW{}, four)
	skipAll := qSkip.All()
	if len(skipAll) != 4 {
		t.Fatalf("skip count = %d", len(skipAll))
	}
	if _, ok := skipAll[0].(*dumbMW); !ok || skipAll[2] != two || skipAll[3] != four {
		t.Fatalf("skip order = %#v", skipAll)
	}

	// testInsertAfterInvalid appends to end
	qInv := cakehttp.NewMiddlewareQueue().Add(two).Add(one).InsertAfter("InvalidClass", four)
	if qInv.Count() != 3 || qInv.All()[2] != four {
		t.Fatal("InsertAfter invalid should append")
	}
}
