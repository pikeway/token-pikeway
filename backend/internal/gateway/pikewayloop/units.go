package pikewayloop

import (
	"bytes"
	"hash/maphash"
	"strings"
	"unicode"
	"unicode/utf8"
)

// units.go finds repetition. A reply is cut into units, its lines and
// sentences, and three rules look at the newest ones:
//
//   - few: 256 units of prose use at most 24 different ones. The order can vary.
//   - cycle: the same block of units comes again and again, exactly.
//   - unbroken: several thousand characters without a break are a few words, or
//     one piece, over and over.
//
// Ordinary output stays clear of them. Code, tables, lists, and logs differ in
// names, numbers, and cells from line to line. Units without a word, such as
// braces or rows of numbers, never count as prose, and changing numbers between
// equal tags count as progress.

const (
	fewWindow     = 256  // prose units that are compared
	fewDistinct   = 24   // most different units of a loop among them
	cyclePeriod   = 64   // longest repeating block in units
	maxUnit       = 4096 // bytes after which a unit without a break is cut
	keptUnit      = 256  // bytes that tell prose units apart
	unbrokenUnits = 2    // cut units in a row that are a loop
	unbrokenWords = 8    // most different words of an unbroken loop

	argumentWindow = 1024  // argument lines that are kept
	argumentLines  = 512   // fewest repeating argument lines of a loop
	argumentBytes  = 16384 // fewest repeating argument bytes of a loop below the full window
	argumentCuts   = 4     // cut argument units in a row that are a loop
	blankArguments = 32768 // blank characters in a row that no real call contains
)

var seed = maphash.MakeSeed()

// unit is one line or sentence.
type unit struct {
	sum    uint64 // exact content
	size   int    // bytes
	word   bool   // contains a word
	number bool   // contains a digit but no word
}

// history keeps the newest units and grows up to its limit.
type history struct {
	units []unit
	count int // units seen
}

// prose watches reasoning or text.
type prose struct {
	open     []byte         // unit being written
	letters  bool           // the open unit has a letter, so a stop after it ends a sentence
	stop     bool           // the open unit ends with such a stop
	all      history        // every unit
	words    history        // units with a word, by their normalized content
	kinds    map[uint64]int // occurrences in words
	unbroken int            // cut units in a row that repeat a few words
}

// arguments watches one tool call. Code inside JSON arguments has escaped line
// breaks, which are read as the breaks they stand for.
type arguments struct {
	open    []byte  // line being written
	escape  bool    // the last character began an escape
	blank   int     // blank characters in a row
	lines   history // lines with content
	repeats int     // cut lines in a row that repeat one piece
}

// push adds a unit and returns the one that left, if any.
func (h *history) push(u unit, limit int) (old unit, full bool) {
	h.count++
	if len(h.units) < limit {
		h.units = append(h.units, u)
		return unit{}, false
	}
	slot := &h.units[(h.count-1)%limit]
	old, *slot = *slot, u
	return old, true
}

// at returns a unit by its distance from the newest.
func (h *history) at(back int) unit { return h.units[(h.count-1-back)%len(h.units)] }

// cycle returns how many of the newest units repeat one block for at least the
// given number of rounds. Half of them must contain a word.
func (h *history) cycle(rounds, least int) (units, size int) {
	if len(h.units) < least {
		return 0, 0
	}
	newest := h.at(0).sum
	for period := 1; period <= min(cyclePeriod, len(h.units)/rounds); period++ {
		if h.at(period).sum != newest {
			continue
		}
		length := period
		for length < len(h.units) && h.at(length).sum == h.at(length-period).sum {
			length++
		}
		if length < max(least, rounds*period) {
			continue
		}
		words, size := 0, 0
		for back := range length {
			u := h.at(back)
			size += u.size
			if u.word {
				words++
			}
		}
		if words*2 >= length {
			return length, size
		}
	}
	return 0, 0
}

// numbers counts different units that contain a number but no word, up to limit.
func (h *history) numbers(limit int) int {
	seen := make(map[uint64]bool, limit)
	for back := range len(h.units) {
		if u := h.at(back); u.number {
			if seen[u.sum] = true; len(seen) >= limit {
				break
			}
		}
	}
	return len(seen)
}

// add appends streamed text and reports the first loop.
func (p *prose) add(s string) (Trip, bool) {
	for _, c := range s {
		if c == '\n' || p.stop && unicode.IsSpace(c) {
			if trip, looped := p.end(); looped {
				return trip, true
			}
			continue
		}
		p.open = utf8.AppendRune(p.open, c)
		switch c {
		case '。', '！', '？':
			if trip, looped := p.end(); looped {
				return trip, true
			}
			continue
		case '.', '!', '?':
			p.stop = p.letters // the number of a list item ends no sentence
		default:
			p.stop = false
			p.letters = p.letters || unicode.IsLetter(c)
		}
		if len(p.open) >= maxUnit {
			if trip, looped := p.end(); looped {
				return trip, true
			}
		}
	}
	return Trip{}, false
}

// end closes the open unit.
func (p *prose) end() (Trip, bool) {
	raw := p.open
	p.open, p.letters, p.stop = p.open[:0], false, false
	switch {
	case len(raw) < maxUnit/8 || !repeatsWords(raw):
		p.unbroken = 0
	case len(raw) >= maxUnit:
		if p.unbroken++; p.unbroken >= unbrokenUnits {
			return Trip{Kind: "unbroken", Window: p.unbroken * maxUnit}, true
		}
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return Trip{}, false
	}
	u := unit{sum: maphash.Bytes(seed, trimmed), size: len(trimmed), word: hasWord(trimmed)}
	u.number = !u.word && bytes.ContainsFunc(trimmed, unicode.IsDigit)
	p.all.push(u, fewWindow)
	if !u.word {
		return Trip{}, false
	}
	u.sum = maphash.Bytes(seed, normalized(trimmed))
	if old, left := p.words.push(u, fewWindow); left {
		if p.kinds[old.sum]--; p.kinds[old.sum] == 0 {
			delete(p.kinds, old.sum)
		}
	}
	if p.kinds == nil {
		p.kinds = make(map[uint64]int)
	}
	p.kinds[u.sum]++
	if room := fewDistinct - len(p.kinds); room >= 0 && len(p.words.units) == fewWindow && p.all.numbers(room+1) <= room {
		return Trip{Kind: "few", Window: fewWindow}, true
	}
	if len(p.kinds) > fewDistinct {
		if units, _ := p.all.cycle(4, fewWindow/2); units > 0 {
			return Trip{Kind: "cycle", Window: units}, true
		}
	}
	return Trip{}, false
}

// normalized drops case and closing punctuation, which vary between rounds.
func normalized(s []byte) []byte {
	s = bytes.ToLower(bytes.TrimRightFunc(s, func(c rune) bool { return strings.ContainsRune(".!?。！？,，;；:：…", c) || unicode.IsSpace(c) }))
	return s[:min(len(s), keptUnit)]
}

// add appends a piece of the arguments and reports the first loop.
func (a *arguments) add(s string, escaped bool) (Trip, bool) {
	for i := range len(s) {
		c := s[i]
		switch {
		case a.escape:
			a.escape = false
			switch c {
			case 'n':
				c = '\n'
			case 't':
				c = '\t'
			case 'r':
				c = '\r'
			}
		case escaped && c == '\\':
			a.escape = true
			continue
		}
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' {
			if a.blank++; a.blank >= blankArguments {
				return Trip{Kind: "blank", Window: a.blank}, true
			}
		} else {
			a.blank = 0
		}
		if c != '\n' {
			a.open = append(a.open, c)
		}
		if c == '\n' || len(a.open) >= maxUnit {
			if trip, looped := a.end(); looped {
				return trip, true
			}
		}
	}
	return Trip{}, false
}

// end closes the open line.
func (a *arguments) end() (Trip, bool) {
	line := bytes.TrimSpace(a.open)
	cut := len(a.open) >= maxUnit
	a.open = a.open[:0]
	if len(line) == 0 {
		return Trip{}, false
	}
	word := hasWord(line)
	switch {
	case len(line) < maxUnit/8 || !word || !repeatsPiece(line):
		a.repeats = 0
	case cut:
		if a.repeats++; a.repeats >= argumentCuts {
			return Trip{Kind: "unbroken", Window: a.repeats * maxUnit}, true
		}
	}
	a.lines.push(unit{sum: maphash.Bytes(seed, line), size: len(line), word: word}, argumentWindow)
	if units, size := a.lines.cycle(8, argumentLines); units >= argumentWindow || size >= argumentBytes {
		return Trip{Kind: "cycle", Window: units}, true
	}
	return Trip{}, false
}

// hasWord reports a run of letters without a digit: "Now" or "好", not 0x00, v2, or a hash.
func hasWord(s []byte) bool {
	letters, digits := false, false
	for len(s) > 0 {
		c, size := utf8.DecodeRune(s)
		s = s[size:]
		switch {
		case unicode.IsLetter(c):
			letters = true
		case unicode.IsDigit(c):
			digits = true
		case c != '_':
			if letters && !digits {
				return true
			}
			letters, digits = false, false
		}
	}
	return letters && !digits
}

// repeatsWords reports text that is one piece, or a few words, over and over.
func repeatsWords(s []byte) bool {
	if !hasWord(s) {
		return false
	}
	if repeatsPiece(s) {
		return true
	}
	kinds, count := make(map[string]bool, unbrokenWords), 0
	for word := range bytes.FieldsFuncSeq(s, func(c rune) bool { return !unicode.IsLetter(c) && !unicode.IsDigit(c) && c != '_' }) {
		kinds[string(bytes.ToLower(word))] = true
		if count++; len(kinds) > unbrokenWords {
			return false
		}
	}
	return count*32 >= len(s) // a few very long words are data
}

// repeatsPiece reports four or more exact rounds of one piece. It computes the
// shortest period with the Knuth-Morris-Pratt prefix function.
func repeatsPiece(s []byte) bool {
	prefix := make([]uint16, len(s)) // units are at most a few bytes longer than maxUnit
	match := 0
	for i := 1; i < len(s); i++ {
		for match > 0 && s[i] != s[match] {
			match = int(prefix[match-1])
		}
		if s[i] == s[match] {
			match++
		}
		prefix[i] = uint16(match)
	}
	return len(s) >= 4 && 4*(len(s)-match) <= len(s)
}
