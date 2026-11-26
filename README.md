# zpgo

[![Go Reference](https://pkg.go.dev/badge/github.com/asciimoth/zpgo.svg)][api]

`zpgo` reports progress from Go programs through the Zig progress protocol.
It can draw a task tree in a terminal or send the tree to a parent process.
The tree can include progress from child processes.

`zpgo` requires Go 1.22 or later. Pipe reporting supports Linux, macOS, FreeBSD,
OpenBSD, NetBSD, and DragonFly BSD.

## Installation

```sh
go get github.com/asciimoth/zpgo
```

## Zig progress protocol

The Zig progress protocol sends a task tree from a child process to its parent
through a pipe. Each task has a name, a completed item count, and an estimated
total. The `ZIG_PROGRESS` environment variable contains the pipe's file
descriptor. A parent can merge trees from multiple children into one display.

The protocol works outside the Zig toolchain. You can send reports to any
compatible receiver. To run a Go program and display its progress in a
terminal, use [`zpg`][zpg].

Andrew Kelley describes the format in the [Zig progress protocol specification][spec].
Client libraries are available for Python ([`zppy`][zppy]), Rust
([`zprs`][zprs]), and JavaScript ([`zpjs`][zpjs]).

![zpg displaying a task tree](https://vhs.charm.sh/vhs-5OKsqixxKTapPmjdIv2Qhf.gif)

## Library usage

### Report tasks

Save the following program as `main.go` in your Go module.

```go
package main

import (
    "log"
    "time"

    "github.com/asciimoth/zpgo"
)

func main() {
    if err := run(); err != nil {
        log.Fatal(err)
    }
}

func run() error {
    p, err := zpgo.NewAuto()
    if err != nil {
        return err
    }
    defer p.Close()
    root := p.Root()
    root.SetName("build")
    root.SetEstimatedTotalItems(2)

    for _, name := range []string{"assets", "code"} {
        task := root.Start(name, 10)
        for i := 0; i < 10; i++ {
            time.Sleep(100 * time.Millisecond) // Replace with one item of work.
            task.CompleteOne()
        }
        task.End()
    }
    return nil
}
```

Build and run the program in a terminal to display the task tree.

```sh
go build -o progress-demo .
./progress-demo
```

To send the same tree to a parent, run `zpg ./progress-demo`.

Use `Start` to create a child task. `End` removes the child task and its
descendants, then adds one completed item to the parent. Reserve the parent's
`CompleteOne` calls for other items. Use `defer task.End()` in functions that
can return before the task is complete. The completed item count includes
tasks that end with an error.

`NewAuto` checks these conditions in order and uses the first match.

| Condition | Progress output |
| --- | --- |
| `ZIG_PROGRESS` specifies a usable pipe | Send reports to the parent. |
| Any other set value of `ZIG_PROGRESS` | Disable reporting. |
| `ZPG_NO_PROGRESS=1` | Disable the local display. |
| stderr is a usable terminal | Draw the tree on stderr. |
| stdout is a usable terminal | Draw the tree on stdout. |
| Neither stream is a usable terminal | Disable reporting. |

A usable terminal must be writable. On Windows, the console must also have
processed output and virtual terminal processing enabled. The reporter's
stdout and stderr methods work regardless of the output selected by `NewAuto`.

The repository's `NewAuto` example updates two tasks and writes to stdout and
stderr. See the [NewAuto example](examples/auto/main.go).

From the repository root, run `just run-auto` in a terminal to draw the tree
locally. To send reports to `zpg`, run `just run-auto-zpg` on a supported Unix
platform with `zpg` on `PATH`.

### Render progress in a root process

To draw a local tree with `New`, set `Renderer`, leave `File` nil, and keep
`Disable` false. Unset `ZIG_PROGRESS` before you run the program. If you supply
a pipe, `New` uses that pipe when reporting is enabled. Any value of
`ZIG_PROGRESS`, including an empty value, prevents local rendering.

```go
p, err := zpgo.New(zpgo.Options{
    RootName:            "build",
    EstimatedTotalItems: 2,
    Renderer: &zpgo.RendererOptions{
        Writer: os.Stderr,
    },
})
if err != nil {
    return err
}
defer p.Close()
```

Use the same task methods as in the first example. The renderer draws progress
bars and counts. It draws a spinner for each task with an unknown total and
includes child process progress in the same tree. `Close` clears the display
and leaves the writer open.

From the repository root, run the [standalone example](examples/render/main.go).

```sh
go run ./examples/render
```

The example runs for about eight seconds. It shows file discovery, concurrent
asset and code builds, documentation, test suites, and release packaging.
Nested tasks finish at different times. The file discovery task starts with an
unknown total and sets the total partway through.

To use the same Fira Code bars and spinners as `zpg`, use Fira Code or a font
with the same progress characters. Set `UNICODE_PROGRESS_BAR=true` before
starting the reporter. The renderer uses ASCII bars and spinners for all
other values.

```sh
UNICODE_PROGRESS_BAR=true go run ./examples/render
```

The writer must support ANSI cursor movement and UTF-8. A nil `Writer` selects
`os.Stderr`. An explicit `Renderer` sends ANSI output even if the writer points
to a file or pipe.

`Width` and `Height` specify terminal dimensions in cells. For each zero
value, the renderer uses the current terminal dimension if the writer is an
`*os.File` and the dimension is available. The fallback is 80 columns by 24
rows. The renderer reserves the last column and row. It clips long labels and
excess rows to fit. It replaces control characters, line separators,
direction controls, and invalid UTF-8 in labels with `?`.

Use `Manual`, `RefreshInterval`, and `InitialDelay` to control display updates.
Call `Flush` to redraw the tree. The renderer writes synchronously, so calls
that write to the display, including `Close`, can block. A renderer write
error disables reporting and sets the error returned by `Err`. Local rendering
works on any platform with a suitable writer.

#### Write messages above the tree

Start the display on an empty line. Use the reporter for all output to the
terminal it draws on. Direct writes, including output from child processes,
can disrupt the display.

```go
p.PrintfStdout("built %s\n", name)
p.PrintStderr("checking archive\n")
p.WriteStdout(data)
```

Use `PrintStdout` or `PrintStderr` to format values as `fmt.Print` does. Use
`PrintfStdout` or `PrintfStderr` with a format string. Use `WriteStdout` or
`WriteStderr` to write raw bytes. Each method writes to its named stream and
returns the number of payload bytes written and an error. Check the returned
error for stream write failures. A renderer failure also appears in `p.Err()`.
The methods also work with pipe reporting or with reporting disabled.

A partial line can continue in the next call. If a line wraps or contains
terminal controls, the renderer can wait for a newline before it draws again.
On a terminal in raw mode, use `\r\n` for line breaks.

When a custom writer wraps a stream, the renderer assumes that stdout and
stderr both share its terminal. If the writer has a `Flush() error` method, the
renderer calls it after each display write to keep messages in order.

On Windows, the renderer uses the kernel object to recognize duplicate console
handles for an `*os.File` writer. Opening the same console buffer separately can
give each handle a different kernel object. On OpenBSD and NetBSD, use the same
`*os.File` for shared anonymous pipe output because these pipes lack a unique
file ID.

### Run the combined example

From the repository root, build and run the example on a supported Unix
platform with `zpg` on `PATH`.

```sh
go build -o /tmp/zpgo-demo ./examples/demo
zpg --renderer tree /tmp/zpgo-demo
```

The program starts `zpg --mock` as a child process and uses `ForkExec` to start
a Go worker. Both report progress under `GO demo` and write to stdout and
stderr. See the [combined example](examples/demo/main.go).

### Child processes

On a supported Unix platform, use `Node.Spawn` to start a command with its
own progress pipe. Configure an `exec.Cmd`, pass it to `Spawn`, then call
`cmd.Wait` to wait for the child. The following function uses the reporter
from the first example.

```go
func runWorker(ctx context.Context, p *zpgo.Progress) error {
    task := p.Root().Start("compile", 0)
    defer task.End()

    cmd := exec.CommandContext(ctx, "worker", "--input", "source")
    cmd.Stdout = os.Stdout
    cmd.Stderr = os.Stderr
    if err := task.Spawn(cmd); err != nil {
        return err
    }
    return cmd.Wait()
}
```

Add the `context`, `os`, and `os/exec` imports. Replace `worker` and its
arguments with your command. In a Go worker, call `zpgo.New` to create a
reporter. In other languages, use a compatible protocol library.

The reporter shows the local task state until the first complete child
report. Then the child's root replaces the local task in reports. The
child's descendants appear below that root. If the child's root name is
empty, the reporter uses the local task name. If the child closes its pipe
or exits, the reporter keeps its last complete tree until you end the task.
If a child sends an invalid report, the reporter closes the child's pipe
and keeps its last valid tree.

Wait for the process to exit, then end its task. Use the process exit status
to check whether the command succeeded. Ending a task or closing a reporter
closes its child progress pipes. Your program manages the child processes
separately.

Use a separate task for each process. Processes on different tasks can run at
the same time. Child processes can start children of their own. After a
process starts on a node, a second start on the same active node returns
`ErrProcessAttached`, even after the first process exits. If a process fails
to start, you can reuse the node.

The reporter collects child reports during automatic updates. If you set
`Manual: true`, call `Flush` regularly while children run. Use the same
`NameSize` for the receiver and all reporters in the process tree.

`Spawn` preserves the command's standard streams, context, working directory,
and existing `ExtraFiles`. It copies `Env` and `ExtraFiles` to start the
command and restores both fields before it returns. It sets `ZIG_PROGRESS`
only in the child's environment. If the node has ended or the reporter is
disabled or closed, `Spawn` starts the process with `ZIG_PROGRESS` unset.
Keep the upstream descriptor private to the parent.

### Fork and exec

On a supported Unix platform, `Node.ForkExec` has the same signature as
`syscall.ForkExec`. It copies the process attributes, adds a private progress
pipe, and returns the child process ID (PID) on success. Wait for the child
to exit, then end its task.

For code that starts a Go worker with `ForkExec`, waits with `syscall.Wait4`,
and checks the exit status, see the [combined example](examples/demo/main.go).

Pass the executable path to `Node.ForkExec`. Like `syscall.ForkExec`, it uses
the path as supplied. Pass `os.Environ()` to inherit the environment. A nil
`Env` supplies an empty environment. If the child has a progress pipe,
`ForkExec` adds `ZIG_PROGRESS`. Supply each environment key once because
`syscall.ForkExec` keeps duplicate keys. The child inherits the descriptors
you list in `Files`. To keep the standard streams open, use
`Files: []uintptr{0, 1, 2}`.

To run a Go worker, use `ForkExec` to start a new instance of the current
executable with a worker argument. Create a new reporter in the worker. The Go
runtime requires an exec before the child can run Go code after a fork.
Nested `Spawn` and `ForkExec` calls combine their progress trees. Each process
has its own reporter and environment.

### API reference

Call `zpgo.NewAuto()` to select the output automatically. To configure a
reporter, pass `zpgo.Options` to `zpgo.New`. Both constructors return a
reporter and an error. For full signatures, see the [Go API documentation][api].

| Option | Meaning |
| --- | --- |
| `RootName` | Root task name. |
| `EstimatedTotalItems` | Estimated root task total. Zero means unknown. |
| `File` | Writable pipe. If nil, the reporter checks `ZIG_PROGRESS`. |
| `Renderer` | Local display options. A nil value disables the display. |
| `Disable` | Disable reporting. |
| `Manual` | Disable automatic updates. Use `Flush` to send or draw progress. |
| `RefreshInterval` | Time between reports. Zero uses 80 ms. |
| `InitialDelay` | Delay before the first report. Zero starts immediately. |
| `NameSize` | Name size in bytes. The default is 120. |

Use zero or positive timer durations. `New` returns an error for invalid
options or an unusable explicit `File` when reporting is enabled. If `File`
is nil and `ZIG_PROGRESS` has an unusable value, `New` returns a disabled
reporter with no error. If `ZIG_PROGRESS` is unset and both `File` and
`Renderer` are nil, `New` returns a disabled reporter.

| Reporter method | Action |
| --- | --- |
| `Root()` | Get the root task. |
| `Enabled()` | Check whether pipe reporting or local rendering is active. |
| `Flush()` | Collect child reports and send or draw the current tree. |
| `PrintStdout()`, `PrintStderr()` | Print values above the tree. |
| `PrintfStdout()`, `PrintfStderr()` | Print with a format string. |
| `WriteStdout()`, `WriteStderr()` | Write raw bytes to the named stream. |
| `Err()` | Get the first permanent error from the progress pipe or renderer. |
| `Close()` | Finish reporting and free resources. |

Use `defer p.Close()` to release the reporter's resources when the function
returns. Ending the root task also closes the reporter. `Close` clears the
display or tries to send a final report with the current completed counts.
For report delivery and error handling, see
[Platforms and pipe handling](#platforms-and-pipe-handling).

| Node method | Action |
| --- | --- |
| `Start(name, total)` | Create a child task. A total of zero means unknown. |
| `Spawn(cmd)` | Start a command and collect its progress. |
| `ForkExec(path, argv, attr)` | Fork and exec on supported Unix systems. |
| `CompleteOne()` | Add one completed item. |
| `Add(count)` | Add completed items. |
| `SetCompletedItems(count)` | Set the completed count. |
| `SetEstimatedTotalItems(count)` | Set the estimated total. |
| `IncreaseEstimatedTotalItems(count)` | Add to the estimated total. |
| `SetName(name)` | Change the task name. |
| `End()` | Remove the branch and count the task as completed in its parent. |

All task and reporter methods are safe for concurrent use. Use a pointer to
share a `Progress`. Copies of a `Node` value refer to the same task. The zero
values of `Progress` and `Node` are safe and disabled. Repeated `End` calls and
updates to ended nodes have no effect. `Spawn` and `ForkExec` can still start
processes on ended nodes. Finish configuring an `exec.Cmd` and its attributes
before starting the command.

## Technical details

### Protocol compatibility and limits

The default name size is 120 bytes. For the format in the published
specification, set `NameSize: 40`. A receiver can read reports only if their
name size matches its own. The protocol has no name size negotiation.
Configure the same size on the receiver and all child reporters. See the
[published specification][spec].

Use one reporter per output pipe because each report replaces the previous task
tree. Multiple writers can overwrite each other's progress or mix packet bytes.
To combine reports from separate processes, use `Spawn` or `ForkExec`. These
methods give each child process a private pipe.

The library stops a name at the first NUL and truncates it to the configured
byte limit. If the name is valid UTF-8, the library truncates it at a character
boundary. Go strings can also carry raw name bytes.

The library caps completed item counts at `2^32-1`. It caps estimated totals
at `2^32-2` because Zig reserves the next value. A completed count can exceed
the estimated total.

A report holds up to 253 nodes, including the root. Local tasks take priority
over descendants from child reports. When all 253 local slots are in use,
`Start` returns a node whose updates have no effect. End tasks to free slots.
Handles for ended tasks stay inactive.

### Platforms and pipe handling

On platforms without pipe support, `ZIG_PROGRESS` gives a disabled reporter.
If you supply a `File` on one of those platforms with reporting enabled,
`New` returns `ErrUnsupported`. Set `Disable: true` to create a disabled
reporter with that `File`.

`New` duplicates a supplied `File`. The caller owns the original file. `New`
also duplicates the descriptor from `ZIG_PROGRESS` and marks the original
descriptor close-on-exec. The original stays open.

`New` sets the pipe to nonblocking mode. This affects all copies of that
descriptor. Keep the pipe in nonblocking mode while reporting is active.
Changing the mode or calling `File.Fd` can make `Flush` and `Close` block on a
full pipe.

`Flush` returns `ErrWouldBlock` when the pipe has too little space for the
full report. Retry later. The reporter finishes partial packets before it
sends newer packets. A permanent write error disables reporting. Use `Err`
to get that error.

`Close` tries to send the final report and returns `ErrWouldBlock` if the
pipe has too little space. If your application needs to send the final report,
retry `Flush` while the receiver is active. Close the reporter after `Flush`
succeeds.

## Tests

Run `just test-race` to test with the race detector. Run `just coverage` to
get a statement coverage report. Tests cover malformed child packets, partial
reports, unsafe terminal labels, tree limits, output errors, and resource
cleanup.

Run `just test-fuzz 30s` to fuzz each target for 30 seconds with two workers.
The six targets cover packet decoding, name truncation, label rendering, tree
validation, decoded report rendering, and fragmented reports through real
pipes. The pipe target requires a supported Unix platform.

The normal test suite also runs the fuzz seeds. The fuzzer saves inputs
that cause failures in `testdata/fuzz` so you can reproduce the failures.

## Share your project

To help track use of the Zig progress protocol outside the Zig toolchain, share
a link to your project in an [issue][issues] or [pull request][pulls].

To help people find related projects, use the `zig-progress-protocol` tag on
other platforms. On GitHub, add the [`zig-progress-protocol` topic][topic].

## License

This repository uses the [CC0 1.0 Universal license](LICENSE).

<!-- markdownlint-disable MD033 -->
<p xmlns:dct="http://purl.org/dc/terms/">
  <a rel="license"
     href="http://creativecommons.org/publicdomain/zero/1.0/">
    <img src="http://i.creativecommons.org/p/zero/1.0/88x31.png"
         style="border-style: none;" alt="CC0" />
  </a>
  <br />
  To the extent possible under law,
  <a rel="dct:publisher"
     href="https://github.com/asciimoth">
    <span property="dct:title">ASCIIMoth</span></a>
  has waived all copyright and related or neighboring rights to
  <span property="dct:title">zpgo</span>.
</p>
<!-- markdownlint-enable MD033 -->

[api]: https://pkg.go.dev/github.com/asciimoth/zpgo
[spec]: https://andrewkelley.me/post/zig-new-cli-progress-bar-explained.html#the-zig-progress-protocol-specification
[zpg]: https://github.com/asciimoth/zpg
[zppy]: https://github.com/asciimoth/zppy
[zprs]: https://github.com/asciimoth/zprs
[zpjs]: https://github.com/asciimoth/zpjs
[issues]: https://github.com/asciimoth/zpgo/issues
[pulls]: https://github.com/asciimoth/zpgo/pulls
[topic]: https://github.com/topics/zig-progress-protocol
