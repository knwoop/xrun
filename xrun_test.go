package xrun_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/knwoop/xrun"
)

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

type ctxKey string

// simpleExecutor runs f exactly once.
func simpleExecutor(ctx context.Context, f func(ctx context.Context) error) error {
	return f(ctx)
}

// retryExecutor returns an Executor that calls f up to maxAttempts times,
// stopping on the first nil error.
func retryExecutor(maxAttempts int) xrun.Executor {
	return func(ctx context.Context, f func(ctx context.Context) error) error {
		var err error
		for i := 0; i < maxAttempts; i++ {
			if err = f(ctx); err == nil {
				return nil
			}
		}
		return err
	}
}

// ---------------------------------------------------------------------------
// Do tests
// ---------------------------------------------------------------------------

func TestDo_Success(t *testing.T) {
	got, err := xrun.Do(context.Background(), simpleExecutor, func(ctx context.Context) (string, error) {
		return "hello", nil
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "hello" {
		t.Fatalf("got %q, want %q", got, "hello")
	}
}

func TestDo_RetryOverwritesResult(t *testing.T) {
	attempt := 0
	exec := retryExecutor(3)

	got, err := xrun.Do(context.Background(), exec, func(ctx context.Context) (int, error) {
		attempt++
		if attempt < 3 {
			return attempt * 10, fmt.Errorf("transient (attempt %d)", attempt)
		}
		return attempt * 10, nil
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != 30 {
		t.Fatalf("got %d, want 30 (last attempt result)", got)
	}
}

func TestDo_FuncError(t *testing.T) {
	want := errors.New("func failed")

	got, err := xrun.Do(context.Background(), simpleExecutor, func(ctx context.Context) (*string, error) {
		return nil, want
	})
	if !errors.Is(err, want) {
		t.Fatalf("got error %v, want %v", err, want)
	}
	if got != nil {
		t.Fatalf("got %v, want nil", got)
	}
}

func TestDo_ExecutorError(t *testing.T) {
	execErr := errors.New("executor failed")
	failingExecutor := func(ctx context.Context, f func(ctx context.Context) error) error {
		_ = f(ctx)
		return execErr
	}

	got, err := xrun.Do(context.Background(), failingExecutor, func(ctx context.Context) (int, error) {
		return 42, nil
	})
	if !errors.Is(err, execErr) {
		t.Fatalf("got error %v, want %v", err, execErr)
	}
	if got != 0 {
		t.Fatalf("got %d, want 0 (zero value)", got)
	}
}

func TestDo_ZeroValueResult(t *testing.T) {
	got, err := xrun.Do(context.Background(), simpleExecutor, func(ctx context.Context) (int, error) {
		return 0, nil
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != 0 {
		t.Fatalf("got %d, want 0", got)
	}
}

func TestDo_SpannerRetryScenario(t *testing.T) {
	// Simulates a Spanner-like retry where the first attempt conditionally
	// sets a result and the second attempt does not, ensuring the stale
	// value is not returned.
	attempt := 0
	abortErr := errors.New("transaction aborted")

	spannerLikeExecutor := func(ctx context.Context, f func(ctx context.Context) error) error {
		// First attempt: aborts
		if err := f(ctx); err != nil && !errors.Is(err, abortErr) {
			return err
		}
		// Second attempt: succeeds
		return f(ctx)
	}

	type Row struct {
		ID   int
		Done bool
	}

	got, err := xrun.Do(context.Background(), spannerLikeExecutor, func(ctx context.Context) (Row, error) {
		attempt++
		if attempt == 1 {
			return Row{ID: 99, Done: true}, abortErr
		}
		// Second attempt: condition not met, return zero value
		return Row{}, nil
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.ID != 0 || got.Done {
		t.Fatalf("got %+v, want zero Row (stale value was not cleared)", got)
	}
}

// ---------------------------------------------------------------------------
// Compose tests
// ---------------------------------------------------------------------------

func TestCompose_ExecutionOrder(t *testing.T) {
	var order []string

	a := func(ctx context.Context, f func(ctx context.Context) error) error {
		order = append(order, "A-before")
		err := f(ctx)
		order = append(order, "A-after")
		return err
	}
	b := func(ctx context.Context, f func(ctx context.Context) error) error {
		order = append(order, "B-before")
		err := f(ctx)
		order = append(order, "B-after")
		return err
	}

	composed := xrun.Compose(a, b)
	err := composed(context.Background(), func(ctx context.Context) error {
		order = append(order, "inner")
		return nil
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	want := []string{"A-before", "B-before", "inner", "B-after", "A-after"}
	if len(order) != len(want) {
		t.Fatalf("got %v, want %v", order, want)
	}
	for i := range want {
		if order[i] != want[i] {
			t.Fatalf("order[%d] = %q, want %q\nfull: %v", i, order[i], want[i], order)
		}
	}
}

func TestCompose_ZeroExecutors(t *testing.T) {
	composed := xrun.Compose()
	called := false
	err := composed(context.Background(), func(ctx context.Context) error {
		called = true
		return nil
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !called {
		t.Fatal("inner function was not called")
	}
}

func TestCompose_SingleExecutor(t *testing.T) {
	called := false
	exec := func(ctx context.Context, f func(ctx context.Context) error) error {
		called = true
		return f(ctx)
	}

	composed := xrun.Compose(exec)
	err := composed(context.Background(), func(ctx context.Context) error {
		return nil
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !called {
		t.Fatal("executor was not called")
	}
}

func TestCompose_ThreeExecutors(t *testing.T) {
	var order []string
	makeExec := func(name string) xrun.Executor {
		return func(ctx context.Context, f func(ctx context.Context) error) error {
			order = append(order, name+"-before")
			err := f(ctx)
			order = append(order, name+"-after")
			return err
		}
	}

	composed := xrun.Compose(makeExec("A"), makeExec("B"), makeExec("C"))
	err := composed(context.Background(), func(ctx context.Context) error {
		order = append(order, "inner")
		return nil
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	want := []string{"A-before", "B-before", "C-before", "inner", "C-after", "B-after", "A-after"}
	if len(order) != len(want) {
		t.Fatalf("got %v, want %v", order, want)
	}
	for i := range want {
		if order[i] != want[i] {
			t.Fatalf("order[%d] = %q, want %q", i, order[i], want[i])
		}
	}
}

func TestCompose_OuterError(t *testing.T) {
	outerErr := errors.New("outer failed")
	outer := func(ctx context.Context, f func(ctx context.Context) error) error {
		return outerErr
	}
	innerCalled := false
	inner := func(ctx context.Context, f func(ctx context.Context) error) error {
		innerCalled = true
		return f(ctx)
	}

	composed := xrun.Compose(outer, inner)
	err := composed(context.Background(), func(ctx context.Context) error {
		return nil
	})
	if !errors.Is(err, outerErr) {
		t.Fatalf("got %v, want %v", err, outerErr)
	}
	if innerCalled {
		t.Fatal("inner executor should not have been called")
	}
}

func TestCompose_InnerError(t *testing.T) {
	innerErr := errors.New("inner failed")
	outer := func(ctx context.Context, f func(ctx context.Context) error) error {
		return f(ctx)
	}
	inner := func(ctx context.Context, f func(ctx context.Context) error) error {
		return innerErr
	}

	composed := xrun.Compose(outer, inner)
	err := composed(context.Background(), func(ctx context.Context) error {
		return nil
	})
	if !errors.Is(err, innerErr) {
		t.Fatalf("got %v, want %v", err, innerErr)
	}
}

func TestCompose_ContextPropagation(t *testing.T) {
	keyA := ctxKey("a")
	keyB := ctxKey("b")

	a := func(ctx context.Context, f func(ctx context.Context) error) error {
		return f(context.WithValue(ctx, keyA, "valueA"))
	}
	b := func(ctx context.Context, f func(ctx context.Context) error) error {
		return f(context.WithValue(ctx, keyB, "valueB"))
	}

	composed := xrun.Compose(a, b)
	err := composed(context.Background(), func(ctx context.Context) error {
		if v := ctx.Value(keyA); v != "valueA" {
			t.Fatalf("keyA = %v, want %q", v, "valueA")
		}
		if v := ctx.Value(keyB); v != "valueB" {
			t.Fatalf("keyB = %v, want %q", v, "valueB")
		}
		return nil
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

// ---------------------------------------------------------------------------
// Do + Compose integration
// ---------------------------------------------------------------------------

func TestDoWithCompose(t *testing.T) {
	var order []string

	lock := func(ctx context.Context, f func(ctx context.Context) error) error {
		order = append(order, "lock")
		defer func() { order = append(order, "unlock") }()
		return f(ctx)
	}
	tx := func(ctx context.Context, f func(ctx context.Context) error) error {
		order = append(order, "begin-tx")
		defer func() { order = append(order, "end-tx") }()
		return f(ctx)
	}

	composed := xrun.Compose(lock, tx)
	got, err := xrun.Do(context.Background(), composed, func(ctx context.Context) (string, error) {
		order = append(order, "work")
		return "result", nil
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "result" {
		t.Fatalf("got %q, want %q", got, "result")
	}

	want := []string{"lock", "begin-tx", "work", "end-tx", "unlock"}
	if len(order) != len(want) {
		t.Fatalf("got %v, want %v", order, want)
	}
	for i := range want {
		if order[i] != want[i] {
			t.Fatalf("order[%d] = %q, want %q", i, order[i], want[i])
		}
	}
}
