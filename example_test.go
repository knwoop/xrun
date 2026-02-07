package xrun_test

import (
	"context"
	"fmt"
	"log"

	"github.com/knwoop/xrun"
)

func ExampleDo() {
	// Simulate a transaction-like executor.
	withTransaction := func(ctx context.Context, f func(ctx context.Context) error) error {
		// begin tx
		err := f(ctx)
		// commit or rollback
		return err
	}

	result, err := xrun.Do(context.Background(), withTransaction, func(ctx context.Context) (string, error) {
		return "row-123", nil
	})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(result)
	// Output: row-123
}

func ExampleCompose() {
	withLock := func(ctx context.Context, f func(ctx context.Context) error) error {
		fmt.Println("acquire lock")
		err := f(ctx)
		fmt.Println("release lock")
		return err
	}

	withTransaction := func(ctx context.Context, f func(ctx context.Context) error) error {
		fmt.Println("begin tx")
		err := f(ctx)
		fmt.Println("commit tx")
		return err
	}

	composed := xrun.Compose(withLock, withTransaction)

	result, err := xrun.Do(context.Background(), composed, func(ctx context.Context) (string, error) {
		fmt.Println("do work")
		return "done", nil
	})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("result:", result)
	// Output:
	// acquire lock
	// begin tx
	// do work
	// commit tx
	// release lock
	// result: done
}
