// Package text holds core's internal text measurement cache and layout-hash
// helpers. It belongs to core's text subsystem and depends only on
// internal/driver, with no package initializers.
package text

import (
	"hash/maphash"
	"math"

	"github.com/nsgo-dev/nsgo/internal/driver"
)

// MeasureCacheSize is the maximum number of entries kept in each generation
// of a MeasureCache.
const MeasureCacheSize = 1024

// MeasureCache is what texts measured, per engine, as NSH's MeasureCache:
// sizes keyed by a hash of what lays a text out (its colors left out) and
// the width it wraps at, so identical texts, such as a list's rows or a
// value that comes back, measure once. It keeps two generations of at
// most MeasureCacheSize entries: a full one becomes the old one, and an
// old entry used again moves back.
type MeasureCache struct {
	// Batcher, when the engine is one, measures the words of a text together.
	Batcher driver.TextBatcher

	seed     maphash.Seed
	now, old map[measureKey]driver.Size
}

// measureKey is a text's layout hash and a width; Auto is a NaN, which no
// map can key on, so it has a flag of its own.
type measureKey struct {
	text  uint64
	width float32
	auto  bool
}

// NewMeasureCache returns an empty MeasureCache with a fresh hash seed.
func NewMeasureCache() MeasureCache {
	return MeasureCache{
		seed: maphash.MakeSeed(),
		now:  map[measureKey]driver.Size{},
		old:  map[measureKey]driver.Size{},
	}
}

// Len returns the total number of cached measurements across both generations.
func (c *MeasureCache) Len() int {
	return len(c.now) + len(c.old)
}

// Has reports whether the cache already holds a measurement for (text, width).
func (c *MeasureCache) Has(text uint64, width driver.Points) bool {
	k := measureKey{text: text}
	if width.IsAuto() {
		k.auto = true
	} else {
		k.width = float32(width)
	}
	if _, ok := c.now[k]; ok {
		return true
	}
	_, ok := c.old[k]
	return ok
}

// Put stores a precomputed measurement for (text, width).
func (c *MeasureCache) Put(text uint64, width driver.Points, size driver.Size) {
	k := measureKey{text: text}
	if width.IsAuto() {
		k.auto = true
	} else {
		k.width = float32(width)
	}
	c.put(k, size)
}

// Size returns what p, prepared from a text of layout hash text, measures
// wrapped at width.
func (c *MeasureCache) Size(text uint64, p driver.PreparedText, width driver.Points) driver.Size {
	k := measureKey{text: text}
	if width.IsAuto() {
		k.auto = true
	} else {
		k.width = float32(width)
	}
	if s, ok := c.now[k]; ok {
		return s
	}
	s, ok := c.old[k]
	if !ok {
		s = p.Measure(width)
	}
	c.put(k, s)
	return s
}

func (c *MeasureCache) put(k measureKey, s driver.Size) {
	if len(c.now) >= MeasureCacheSize {
		c.old, c.now = c.now, c.old
		clear(c.now)
	}
	c.now[k] = s
}

// Words returns how wide each of words measures unwrapped, asking the Batcher
// for those not in the cache in one batch.
func (c *MeasureCache) Words(engine driver.TextEngine, words []driver.AttributedText) []driver.Points {
	widths := make([]driver.Points, len(words))
	var reqs []driver.TextMeasureRequest
	var asked []int // the word of each request
	hashes := make([]uint64, len(words))
	first := map[uint64]int{}
	for i := range words {
		h := c.Hash(&words[i])
		hashes[i] = h
		if _, ok := first[h]; ok {
			continue
		}
		first[h] = i
		if c.Has(h, driver.Auto) {
			widths[i] = c.Size(h, nil, driver.Auto).Width
			continue
		}
		reqs = append(reqs, driver.TextMeasureRequest{Prepared: engine.Prepare(&words[i]), MaxWidth: driver.Auto})
		asked = append(asked, i)
	}
	if len(reqs) > 0 {
		sizes, completed := c.Batcher.MeasureBatch(reqs)
		for k, r := range reqs {
			i := asked[k]
			if k < completed {
				c.Put(hashes[i], driver.Auto, sizes[k])
				widths[i] = sizes[k].Width
			} else {
				widths[i] = c.Size(hashes[i], r.Prepared, driver.Auto).Width
			}
			r.Prepared.Release()
		}
	}
	for i, h := range hashes {
		widths[i] = widths[first[h]]
	}
	return widths
}

// Word returns how wide at measures unwrapped, preparing it only
// when the cache has not measured it. at is one word of a larger
// text, spans and attachments included, and the hash covers them.
func (c *MeasureCache) Word(engine driver.TextEngine, at *driver.AttributedText) driver.Points {
	h := c.Hash(at)
	k := measureKey{text: h, auto: true}
	if s, ok := c.now[k]; ok {
		return s.Width
	}
	s, ok := c.old[k]
	if !ok {
		p := engine.Prepare(at)
		s = p.Measure(driver.Auto)
		p.Release()
	}
	c.put(k, s)
	return s.Width
}

// Hash is the layout hash of at: what measuring it depends on, which is
// all of it but its colors and shadow.
func (c *MeasureCache) Hash(at *driver.AttributedText) uint64 {
	return Hash(c.seed, at)
}

// Hash is the layout hash of at under seed: what measuring it depends on,
// which is all of it but its colors and shadow.
func Hash(seed maphash.Seed, at *driver.AttributedText) uint64 {
	var h maphash.Hash
	h.SetSeed(seed)
	h.WriteString(at.Text)
	writeStyle(&h, at.Style)
	var b [8]byte
	word := func(v uint64) {
		for i := range b {
			b[i] = byte(v >> (8 * i))
		}
		h.Write(b[:])
	}
	word(uint64(at.MaxLines))
	word(uint64(at.Ellipsize))
	word(uint64(len(at.Spans)))
	for _, sp := range at.Spans {
		word(uint64(sp.Start))
		word(uint64(sp.End))
		writeStyle(&h, sp.Style)
	}
	word(uint64(len(at.Attachments)))
	for _, a := range at.Attachments {
		word(uint64(a.Offset))
		word(uint64(math.Float32bits(float32(a.Size.Width)))<<32 | uint64(math.Float32bits(float32(a.Size.Height))))
		word(uint64(a.Align) | uint64(math.Float32bits(float32(a.Descent)))<<32)
	}
	return h.Sum64()
}

// writeStyle writes what of s lays text out: all of it but its colors.
func writeStyle(h *maphash.Hash, s driver.TextStyle) {
	k := driver.TextStyleKeyOf(s)
	k.Color, k.DecorationColor = 0, 0
	maphash.WriteComparable(h, k)
}
