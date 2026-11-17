// This example needs exclusive access to the terminal used by stderr.
package main

import (
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/asciimoth/zpgo"
)

func main() {
	if err := run(); err != nil {
		// run closes the renderer before this message is printed.
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() (err error) {
	p, err := zpgo.New(zpgo.Options{
		RootName:            "build",
		EstimatedTotalItems: 4,
		Renderer:            &zpgo.RendererOptions{Writer: os.Stderr},
	})
	if err != nil {
		return err
	}
	defer func() { err = p.Close() }()

	root := p.Root()
	discover(root)
	build(root)
	test(root)
	pack(root)
	return nil
}

// Discovery starts with an unknown total, then switches from a spinner to a bar.
func discover(parent zpgo.Node) {
	task := parent.Start("discover source files", 0)
	defer task.End()
	for i := 0; i < 12; i++ {
		time.Sleep(100 * time.Millisecond)
		task.CompleteOne()
		if i == 5 {
			task.SetEstimatedTotalItems(12)
			task.SetName("index source files")
		}
	}
}

func build(parent zpgo.Node) {
	task := parent.Start("build targets", 3)
	defer task.End()
	// Start siblings before the workers to keep their display order stable.
	assets := task.Start("assets", 3)
	code := task.Start("code", 2)
	docs := task.Start("documentation", 2)
	parallel(
		func() {
			defer assets.End()
			images := assets.Start("images", 2)
			parallel(
				func() {
					defer images.End()
					parallel(
						func() { work(images, "resize photos", 24, 100*time.Millisecond) },
						func() { work(images, "compress icons", 18, 90*time.Millisecond) },
					)
				},
				func() { work(assets, "compile stylesheets", 16, 110*time.Millisecond) },
				func() { work(assets, "subset fonts", 10, 140*time.Millisecond) },
			)
		},
		func() {
			defer code.End()
			parallel(
				func() { compile(code, "frontend") },
				func() { compile(code, "backend") },
			)
		},
		func() {
			defer docs.End()
			parallel(
				func() { work(docs, "API reference", 20, 100*time.Millisecond) },
				func() { work(docs, "user guide", 12, 150*time.Millisecond) },
			)
		},
	)
}

func compile(parent zpgo.Node, name string) {
	task := parent.Start(name, 3)
	defer task.End()
	work(task, "parse", 12, 60*time.Millisecond)
	work(task, "type check", 18, 70*time.Millisecond)
	work(task, "emit objects", 10, 80*time.Millisecond)
}

func test(parent zpgo.Node) {
	task := parent.Start("test suites", 3)
	defer task.End()
	parallel(
		func() { work(task, "unit tests", 36, 45*time.Millisecond) },
		func() { work(task, "integration tests", 12, 150*time.Millisecond) },
		func() { work(task, "documentation examples", 8, 120*time.Millisecond) },
	)
}

func pack(parent zpgo.Node) {
	task := parent.Start("package release", 3)
	defer task.End()
	work(task, "write manifest", 4, 80*time.Millisecond)
	work(task, "compress archive", 16, 60*time.Millisecond)
	work(task, "calculate checksums", 6, 80*time.Millisecond)
}

// work simulates a leaf task. End completes one item in its parent; do not also
// call CompleteOne on the parent for this task.
func work(parent zpgo.Node, name string, items int, delay time.Duration) {
	task := parent.Start(name, uint64(items))
	defer task.End()
	for i := 0; i < items; i++ {
		time.Sleep(delay) // Replace with one item of work.
		task.CompleteOne()
	}
}

// Each group waits for all its workers before its parent task can end.
func parallel(tasks ...func()) {
	var wg sync.WaitGroup
	for _, task := range tasks {
		wg.Add(1)
		go func() {
			defer wg.Done()
			task()
		}()
	}
	wg.Wait()
}
