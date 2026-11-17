package zpgo

import (
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"testing"
)

func TestDecodeEveryParentByte(t *testing.T) {
	for _, size := range []int{40, 120} {
		for node := 0; node < 3; node++ {
			for parent := 0; parent < 256; parent++ {
				records := []record{{parent: 255}, {parent: 0}, {parent: 0}}
				records[node].parent = byte(parent)
				got, ok := decode(encode(records, size), size)
				want := (node == 0 && parent == 255) || (node != 0 && parent < 3 && parent != node)
				if ok != want {
					t.Fatalf("size=%d node=%d parent=%d: accepted=%v, want %v", size, node, parent, ok, want)
				}
				if ok {
					frame, lines := renderTree(got, 79, 23, 0, false)
					checkFrame(t, frame, lines, 79, 23)
					if lines != 3 {
						t.Fatal("valid parent mapping lost a node")
					}
				}
			}
		}
	}
}

func TestDecodeCounterBoundaries(t *testing.T) {
	for _, size := range []int{40, 120} {
		for _, completed := range []uint32{0, 1, math.MaxUint32 - 1, math.MaxUint32} {
			for _, total := range []uint32{0, 1, math.MaxUint32 - 1, math.MaxUint32} {
				for node := 0; node < 2; node++ {
					packet := encode([]record{{parent: 255}, {parent: 0}}, size)
					offset := 1 + node*(8+size)
					binary.LittleEndian.PutUint32(packet[offset:], completed)
					binary.LittleEndian.PutUint32(packet[offset+4:], total)
					records, ok := decode(packet, size)
					if ok != (total != math.MaxUint32) {
						t.Fatalf("counter acceptance: completed=%d total=%d", completed, total)
					}
					if !ok {
						continue
					}
					if records[node].completed != completed || records[node].total != total {
						t.Fatal("decoder changed counters")
					}
					for _, fira := range []bool{false, true} {
						frame, lines := renderTree(records, 79, 23, math.MaxUint64, fira)
						checkFrame(t, frame, lines, 79, 23)
					}
				}
			}
		}
	}
}

func TestMergedChildrenAtCapacity(t *testing.T) {
	for _, size := range []int{40, 120} {
		for _, room := range []int{0, 1, 2, 5, 100, MaxNodes - 3} {
			p := localReporter(t, io.Discard, Options{Manual: true, NameSize: size})
			a, b := p.Root().Start("first", 0), p.Root().Start("second", 0)
			for len(p.nodes) < MaxNodes-room {
				p.Root().Start("local", 0)
			}
			for _, node := range []Node{a, b} {
				child := make([]record, MaxNodes)
				for i := range child {
					child[i] = record{parent: byte(i - 1), name: fmt.Sprintf("imported-%d", i)}
				}
				node.s.child = &childPipe{snapshot: child}
			}
			records := p.snapshotRecords()
			if len(records) != MaxNodes {
				t.Fatalf("capacity=%d: got %d records", room, len(records))
			}
			if _, ok := decode(encode(records, size), size); !ok {
				t.Fatal("merge produced invalid parents")
			}
			for i := 3; i < MaxNodes-room; i++ {
				if records[i].name != "local" {
					t.Fatal("imported child displaced a local node")
				}
			}
			frame, lines := renderTree(records, 79, 23, 0, false)
			checkFrame(t, frame, lines, 79, 23)
			a.End()
			if _, ok := decode(p.snapshot(), size); !ok {
				t.Fatal("ending an imported branch damaged the merge")
			}
			if err := p.Close(); err != nil {
				t.Fatal(err)
			}
		}
	}
}
