package collect

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"unicode/utf16"
)

// The Claude app keeps its page's local storage in a LevelDB folder. This reads
// the latest value of the few keys that contain a given name, and nothing else.
// Every length is checked, because the app may be writing while this reads.

const (
	logBlock   = 32 << 10
	biggestLog = 64 << 20
	biggestVal = 16 << 20
)

type newest struct {
	seq uint64
	val []byte // nil when the key was deleted
}

func levelDB(dir, name string) [][]byte {
	found := map[string]newest{}
	put := func(key []byte, seq uint64, val []byte) {
		if !bytes.Contains(key, []byte(name)) {
			return
		}
		if old, ok := found[string(key)]; !ok || seq >= old.seq {
			found[string(key)] = newest{seq, bytes.Clone(val)}
		}
	}
	paths, _ := filepath.Glob(filepath.Join(dir, "*.l[od][gb]")) // .log and .ldb
	for _, p := range paths {
		if st, err := os.Stat(p); err != nil || st.Size() > biggestLog {
			continue
		}
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		if filepath.Ext(p) == ".log" {
			readLog(data, put)
		} else {
			readTable(data, put)
		}
	}
	var out [][]byte
	for _, n := range found {
		if len(n.val) > 0 {
			out = append(out, webText(n.val))
		}
	}
	return out
}

// webText decodes a local storage value: a byte for the encoding, then the text.
func webText(b []byte) []byte {
	var r []rune
	if b[0] == 0 {
		u := make([]uint16, 0, len(b)/2)
		for i := 1; i+1 < len(b); i += 2 {
			u = append(u, binary.LittleEndian.Uint16(b[i:]))
		}
		r = utf16.Decode(u)
	} else {
		for _, c := range b[1:] {
			r = append(r, rune(c))
		}
	}
	return []byte(string(r))
}

// cut takes n bytes off the front of b.
func cut(b *[]byte, n uint64) ([]byte, bool) {
	if n > uint64(len(*b)) {
		return nil, false
	}
	out := (*b)[:n]
	*b = (*b)[n:]
	return out, true
}

func number(b *[]byte) (uint64, bool) {
	v, n := binary.Uvarint(*b)
	if n <= 0 {
		return 0, false
	}
	*b = (*b)[n:]
	return v, true
}

func chunk(b *[]byte) ([]byte, bool) {
	n, ok := number(b)
	if !ok {
		return nil, false
	}
	return cut(b, n)
}

func readLog(data []byte, put func([]byte, uint64, []byte)) {
	var batch []byte
	for start := 0; start < len(data); start += logBlock {
		block := data[start:min(start+logBlock, len(data))]
		for len(block) >= 7 {
			n, kind := binary.LittleEndian.Uint16(block[4:]), block[6]
			block = block[7:]
			part, ok := cut(&block, uint64(n))
			if !ok || kind == 0 {
				break
			}
			if kind == 1 || kind == 2 { // whole, or the first part
				batch = nil
			}
			batch = append(batch, part...)
			if kind == 1 || kind == 4 { // whole, or the last part
				readBatch(batch, put)
			}
		}
	}
}

func readBatch(b []byte, put func([]byte, uint64, []byte)) {
	if len(b) < 12 {
		return
	}
	seq := binary.LittleEndian.Uint64(b)
	for b = b[12:]; len(b) > 0; seq++ {
		kind := b[0]
		b = b[1:]
		key, ok := chunk(&b)
		if !ok {
			return
		}
		var val []byte
		if kind == 1 {
			if val, ok = chunk(&b); !ok {
				return
			}
		}
		put(key, seq, val)
	}
}

func readTable(data []byte, put func([]byte, uint64, []byte)) {
	if len(data) < 48 {
		return
	}
	foot := data[len(data)-48:]
	number(&foot) // where the filters are
	number(&foot)
	entries(blockAt(data, &foot), func(_, where []byte) {
		entries(blockAt(data, &where), func(key, val []byte) {
			if len(key) < 8 {
				return
			}
			tag := binary.LittleEndian.Uint64(key[len(key)-8:])
			if tag&0xff == 0 {
				val = nil
			}
			put(key[:len(key)-8], tag>>8, val)
		})
	})
}

func blockAt(data []byte, where *[]byte) []byte {
	at, ok := number(where)
	n, ok2 := number(where)
	if !ok || !ok2 || at > uint64(len(data)) || n >= uint64(len(data))-at {
		return nil
	}
	block := data[at : at+n]
	if data[at+n] == 1 {
		return unsnappy(block)
	}
	return block
}

func entries(block []byte, do func(key, val []byte)) {
	if len(block) < 4 {
		return
	}
	tail := 4 + 4*uint64(binary.LittleEndian.Uint32(block[len(block)-4:]))
	if tail > uint64(len(block)) {
		return
	}
	block = block[:uint64(len(block))-tail]
	var key []byte
	for len(block) > 0 {
		same, ok := number(&block)
		rest, ok2 := number(&block)
		size, ok3 := number(&block)
		if !ok || !ok2 || !ok3 || same > uint64(len(key)) {
			return
		}
		more, ok := cut(&block, rest)
		val, ok2 := cut(&block, size)
		if !ok || !ok2 {
			return
		}
		key = append(key[:same:same], more...)
		do(key, val)
	}
}

func unsnappy(b []byte) []byte {
	size, ok := number(&b)
	if !ok || size > biggestVal {
		return nil
	}
	out := make([]byte, 0, size)
	for len(b) > 0 {
		tag := b[0]
		b = b[1:]
		n := uint64(tag >> 2)
		extra := uint64(0) // bytes that follow the tag
		switch {
		case tag&3 == 0 && n >= 60:
			extra = n - 59
		case tag&3 == 1:
			extra = 1
		case tag&3 == 2:
			extra = 2
		case tag&3 == 3:
			extra = 4
		}
		raw, ok := cut(&b, extra)
		if !ok {
			return nil
		}
		var v uint64
		for i, c := range raw {
			v |= uint64(c) << (8 * i)
		}
		if tag&3 == 0 { // new bytes
			if n >= 60 {
				n = v
			}
			lit, ok := cut(&b, n+1)
			if !ok {
				return nil
			}
			out = append(out, lit...)
			continue
		}
		n++ // a copy of earlier bytes, which may overlap itself
		if tag&3 == 1 {
			n, v = uint64(tag>>2&7)+4, v|uint64(tag>>5)<<8
		}
		if v == 0 || v > uint64(len(out)) || uint64(len(out))+n > size {
			return nil
		}
		for ; n > 0; n-- {
			out = append(out, out[uint64(len(out))-v])
		}
	}
	return out
}
