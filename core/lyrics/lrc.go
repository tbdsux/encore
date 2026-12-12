package lyrics

import (
	"encoding/json"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Lyrics is a lyrics document (lyrics.schema.json).
type Lyrics struct {
	FormatVersion     int    `json:"formatVersion"`
	TimingGranularity string `json:"timingGranularity"`
	Lines             []Line `json:"lines"`
}

// Line is one sung line, timed in original media milliseconds; plain lyrics have no times.
type Line struct {
	ID      string  `json:"id"`
	StartMs *int64  `json:"startMs,omitempty"`
	EndMs   *int64  `json:"endMs,omitempty"`
	Singer  string  `json:"singer"`
	Lane    int     `json:"lane"`
	Text    string  `json:"text"`
	Timing  string  `json:"timing,omitempty"` // "word" or "line", set by AI word sync
	Tokens  []Token `json:"tokens,omitempty"`
}

// Token is a timed word (or syllable) of a line, with its trailing space.
type Token struct {
	Text    string `json:"text"`
	StartMs int64  `json:"startMs"`
	EndMs   int64  `json:"endMs"`
}

// Parse reads lyrics in any format the library knows, told apart by content: a lyrics document
// (lyrics.schema.json, as .ksong bundles keep them), UltraStar songs, ASS/SSA karaoke subtitles,
// LRC, or plain text. It returns nil when there are no lyrics.
func Parse(text string, durationMs int64) *Lyrics {
	if strings.HasPrefix(strings.TrimSpace(text), "{") {
		var doc Lyrics
		if json.Unmarshal([]byte(text), &doc) == nil && len(doc.Lines) > 0 {
			return &doc
		}
	}
	if IsUltraStar(text) {
		_, l, _ := ParseUltraStar(text)
		return l
	}
	if strings.Contains(text, "[Events]") {
		return ParseASS(text)
	}
	if l := ParseLRC(text, durationMs); l != nil {
		return l
	}
	return ParsePlain(text)
}

// Words returns the lyrics' text, one line per line, for search.
func (l *Lyrics) Words() string {
	if l == nil {
		return ""
	}
	texts := make([]string, len(l.Lines))
	for i, line := range l.Lines {
		texts[i] = line.Text
	}
	return strings.Join(texts, "\n")
}

var (
	timeTag = regexp.MustCompile(`^\[(\d+):(\d{1,2})(?:[.:](\d{1,3}))?\]`)
	wordTag = regexp.MustCompile(`<(\d+):(\d{1,2})(?:[.:](\d{1,3}))?>`)
	idTag   = regexp.MustCompile(`^\[[^\]]*\]$`)
)

// msPerChar estimates singing time: lines sung back to back run about 95–120 ms per character.
const msPerChar = 120

// ParseLRC reads LRC (`[mm:ss.xx]text`, several stamps per line allowed), and enhanced LRC's word
// stamps (`<mm:ss.xx>word`) into tokens. Plain LRC stamps only line starts, so a line ends after
// its estimated singing time, or at the next stamp if that comes first: the gap to the next stamp
// often holds an instrumental break, which would drag the sweep far behind the singer. Empty
// stamped lines only end the one before. It returns nil when the text has no timed lines.
func ParseLRC(text string, durationMs int64) *Lyrics {
	type stamped struct {
		ms     int64
		text   string
		tokens []Token
	}
	var all []stamped
	for raw := range strings.Lines(text) {
		rest := strings.TrimSpace(raw)
		var times []int64
		for {
			m := timeTag.FindStringSubmatch(rest)
			if m == nil {
				break
			}
			times = append(times, stampMs(m[1], m[2], m[3]))
			rest = rest[len(m[0]):]
		}
		if times == nil {
			continue
		}
		tokens := wordTokens(rest, times[0])
		line := strings.Join(strings.Fields(wordTag.ReplaceAllString(rest, "")), " ")
		for _, ms := range times {
			// A repeated line's word stamps belong to its first stamp: move them along.
			var shifted []Token
			for _, t := range tokens {
				shifted = append(shifted, Token{t.Text, t.StartMs + ms - times[0], t.EndMs + ms - times[0]})
			}
			all = append(all, stamped{ms, line, shifted})
		}
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].ms < all[j].ms })

	var lines []Line
	words := true
	for i, s := range all {
		if s.text == "" {
			continue
		}
		start, end := s.ms, s.ms+singMs(s.text)
		if len(s.tokens) > 0 {
			start, end = min(start, s.tokens[0].StartMs), s.tokens[len(s.tokens)-1].EndMs
		}
		if i+1 < len(all) {
			end = min(end, all[i+1].ms)
		} else if durationMs > start {
			end = min(end, durationMs)
		}
		end = max(end, start)
		for j := range s.tokens {
			s.tokens[j].EndMs = max(min(s.tokens[j].EndMs, end), s.tokens[j].StartMs)
		}
		words = words && len(s.tokens) > 0
		lines = append(lines, timedLine(len(lines), start, end, s.text, s.tokens))
	}
	if lines == nil {
		return nil
	}
	granularity := "line"
	if words {
		granularity = "word"
	}
	return &Lyrics{FormatVersion: 1, TimingGranularity: granularity, Lines: lines}
}

// wordTokens splits a line with enhanced LRC word stamps into tokens. Each stamp starts a word;
// a stamp with nothing after it ends the last one, which otherwise gets its estimated singing
// time. Text before the first stamp starts at the line's stamp. Spaces stay with the word before.
func wordTokens(rest string, lineMs int64) []Token {
	locs := wordTag.FindAllStringSubmatchIndex(rest, -1)
	if locs == nil {
		return nil
	}
	group := func(loc []int, n int) string {
		if loc[2*n] < 0 {
			return ""
		}
		return rest[loc[2*n]:loc[2*n+1]]
	}
	type part struct {
		ms   int64
		text string
	}
	parts := []part{{lineMs, rest[:locs[0][0]]}}
	for i, loc := range locs {
		end := len(rest)
		if i+1 < len(locs) {
			end = locs[i+1][0]
		}
		parts = append(parts, part{stampMs(group(loc, 1), group(loc, 2), group(loc, 3)), rest[loc[1]:end]})
	}
	var tokens []Token
	for i, p := range parts {
		word := strings.Join(strings.Fields(p.text), " ")
		if n := len(tokens); n > 0 && p.text != strings.TrimLeft(p.text, " \t") && !strings.HasSuffix(tokens[n-1].Text, " ") {
			tokens[n-1].Text += " "
		}
		if word == "" {
			continue
		}
		if p.text != strings.TrimRight(p.text, " \t") {
			word += " "
		}
		end := p.ms + singMs(word)
		if i+1 < len(parts) {
			end = parts[i+1].ms
		}
		tokens = append(tokens, Token{Text: word, StartMs: p.ms, EndMs: end})
	}
	if n := len(tokens); n > 0 {
		tokens[n-1].Text = strings.TrimRight(tokens[n-1].Text, " ")
	}
	return tokens
}

// ParsePlain reads unsynced lyrics, one line per line. Lines that are only a bracketed tag
// (`[ar:Toto]`, `[Chorus]`) are not sung, so they are dropped. It returns nil for empty text.
func ParsePlain(text string) *Lyrics {
	var lines []Line
	for raw := range strings.Lines(text) {
		line := strings.Join(strings.Fields(raw), " ")
		if line == "" || idTag.MatchString(line) {
			continue
		}
		lines = append(lines, Line{ID: "l" + strconv.Itoa(len(lines)+1), Singer: "A", Text: line})
	}
	if lines == nil {
		return nil
	}
	return &Lyrics{FormatVersion: 1, TimingGranularity: "plain", Lines: lines}
}

func timedLine(n int, start, end int64, text string, tokens []Token) Line {
	return Line{
		ID: "l" + strconv.Itoa(n+1), StartMs: &start, EndMs: &end, Singer: "A", Text: text, Tokens: tokens,
	}
}

// singMs estimates how long a line takes to sing. A CJK character is a whole syllable, so it
// counts as three.
func singMs(text string) int64 {
	var n int64
	for _, r := range text {
		if r >= 0x2E80 {
			n += 3
		} else {
			n++
		}
	}
	return n * msPerChar
}

func stampMs(minutes, seconds, frac string) int64 {
	m, _ := strconv.ParseInt(minutes, 10, 64)
	s, _ := strconv.ParseInt(seconds, 10, 64)
	f, _ := strconv.ParseInt((frac + "00")[:3], 10, 64) // ".5" and ".50" are both 500 ms
	return (m*60+s)*1000 + f
}
