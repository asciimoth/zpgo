package zpgo

import (
	"encoding/binary"
	"math"
	"testing"
	"unicode/utf8"

	"github.com/rivo/uniseg"
)

func FuzzRendererLabels(f *testing.F) {
	for _, name := range hostileLabels() {
		f.Add(name, uint16(80), uint32(3), uint32(7), uint64(0), false)
		f.Add(name, uint16(2), uint32(math.MaxUint32), uint32(0), uint64(math.MaxUint64), true)
	}
	f.Fuzz(func(t *testing.T, name string, width uint16, completed, total uint32, tick uint64, fira bool) {
		name = wireName(name, DefaultNameSize)
		label := safeLabel(name)
		if !utf8.ValidString(label) {
			t.Fatal("sanitizer emitted invalid UTF-8")
		}
		clipped := clipCells(label, int(width))
		if !utf8.ValidString(clipped) || uniseg.StringWidth(clipped) > int(width) {
			t.Fatalf("bad clipping: %q", clipped)
		}
		records := []record{{name: name, completed: completed, total: total, parent: 255}}
		frame, lines := renderTree(records, int(width), 1, tick, fira)
		checkFrame(t, frame, lines, int(width), 1)
		if width > 0 && total < math.MaxUint32 && lines != 1 {
			t.Fatal("valid record was lost")
		}
	})
}

func FuzzRenderTree(f *testing.F) {
	for _, parents := range [][]byte{{255}, {255, 0, 1, 0}, {255, 2, 0}, {255, 255}, {255, 2, 1}, {0}, nil} {
		data := make([]byte, len(parents)*10)
		for i, parent := range parents {
			data[i*10] = parent
			data[i*10+9] = 'a' + byte(i)
		}
		f.Add(data, uint16(80), uint16(24), false)
	}
	f.Fuzz(func(t *testing.T, data []byte, width, height uint16, fira bool) {
		// Include one node above the protocol limit, without allowing the
		// fuzzer to allocate an unbounded number of records.
		count := min(len(data)/10, MaxNodes+1)
		records := make([]record, count)
		for i := range records {
			part := data[i*10:][:10]
			records[i] = record{
				parent: part[0], completed: binary.LittleEndian.Uint32(part[1:]),
				total: binary.LittleEndian.Uint32(part[5:]), name: string(part[9:]),
			}
		}
		frame, lines := renderTree(records, int(width), int(height), math.MaxUint64, fira)
		checkFrame(t, frame, lines, int(width), int(height))
		// Walk each parent chain independently to decide whether the graph
		// reaches the root. This does not use the renderer's traversal.
		valid := count > 0 && count <= MaxNodes && records[0].parent == 255
		for i, r := range records {
			if r.total == math.MaxUint32 {
				valid = false
			}
			at := i
			for steps := 0; at != 0; steps++ {
				if at >= count || steps >= count {
					valid = false
					break
				}
				at = int(records[at].parent)
			}
		}
		if !valid && (frame != "" || lines != 0) {
			t.Fatal("malformed graph was displayed")
		}
		if valid && width > 0 && lines != min(count, int(height)) {
			t.Fatal("valid nodes were lost")
		}
	})
}

func FuzzDecodeRender(f *testing.F) {
	for _, size := range []int{40, 120} {
		for _, name := range hostileLabels() {
			f.Add(encode([]record{{name: wireName(name, size), parent: 255}, {name: "leaf", parent: 0}}, size), size == 120, uint16(80), uint16(24), false)
		}
		f.Add(encode([]record{{parent: 255}, {parent: 2}, {parent: 0}}, size), size == 120, uint16(2), uint16(2), true)
	}
	f.Add([]byte{255}, true, uint16(80), uint16(24), true)
	f.Fuzz(func(t *testing.T, packet []byte, modern bool, width, height uint16, fira bool) {
		size := LegacyNameSize
		if modern {
			size = DefaultNameSize
		}
		records, ok := decode(packet, size)
		if !ok {
			return
		}
		frame, lines := renderTree(records, int(width), int(height), math.MaxUint64, fira)
		checkFrame(t, frame, lines, int(width), int(height))
		if width > 0 && lines != min(len(records), int(height)) {
			t.Fatal("decoded nodes lost during rendering")
		}
	})
}
