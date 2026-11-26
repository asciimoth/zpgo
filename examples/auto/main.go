// The example reports progress with NewAuto and prints to stdout and stderr.
package main

import (
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/asciimoth/zpgo"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() (err error) {
	p, err := zpgo.NewAuto()
	if err != nil {
		return err
	}
	defer func() {
		err = errors.Join(err, p.Close())
	}()

	const items = 6
	root := p.Root()
	root.SetName("build")
	root.SetEstimatedTotalItems(2)
	if err := work(root.Start("compile", items), items, "compiled file %d\n", p.PrintfStdout); err != nil {
		return err
	}
	return work(root.Start("check", items), items, "checked file %d\n", p.PrintfStderr)
}

func work(task zpgo.Node, items int, message string, printf func(string, ...any) (int, error)) error {
	defer task.End()
	for i := 1; i <= items; i++ {
		time.Sleep(250 * time.Millisecond)
		task.CompleteOne()
		if _, err := printf(message, i); err != nil {
			return err
		}
	}
	return nil
}
