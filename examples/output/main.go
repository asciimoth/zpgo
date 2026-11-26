// Two workers print messages above a local progress tree on stderr.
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

func run() error {
	p, err := zpgo.New(zpgo.Options{
		RootName:            "build",
		EstimatedTotalItems: 2,
		Renderer:            &zpgo.RendererOptions{Writer: os.Stderr},
	})
	if err != nil {
		return err
	}
	compile := p.Root().Start("compile", 8)
	check := p.Root().Start("check", 8)
	compilerDone := make(chan error, 1)
	go func() {
		compilerDone <- work(compile, "compiler", 160*time.Millisecond, p.PrintfStdout)
	}()
	checkErr := work(check, "checker", 210*time.Millisecond, p.PrintfStderr)
	compileErr := <-compilerDone
	return errors.Join(compileErr, checkErr, p.Close())
}

func work(task zpgo.Node, label string, delay time.Duration, printf func(string, ...any) (int, error)) error {
	defer task.End()
	for i := 1; i <= 8; i++ {
		time.Sleep(delay)
		task.CompleteOne()
		if _, err := printf("%s finished item %d\n", label, i); err != nil {
			return err
		}
	}
	return nil
}
