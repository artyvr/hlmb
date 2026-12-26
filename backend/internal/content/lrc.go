package content

import (
	"bufio"
	"regexp"
	"strconv"
	"strings"
)

// LRCLine is a single timestamped lyric line.
type LRCLine struct {
	TimeMS int    `json:"time_ms"`
	Text   string `json:"text"`
}

var lrcStampRE = regexp.MustCompile(`\[(\d{1,3}):(\d{2})(?:[.:](\d{1,3}))?\]`)

// ParseLRC parses LRC/Enhanced LRC text into sorted timestamped lines.
func ParseLRC(content string) []LRCLine {
	out := []LRCLine{}
	sc := bufio.NewScanner(strings.NewReader(content))
	sc.Buffer(make([]byte, 4096), 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		stamps := lrcStampRE.FindAllStringSubmatch(line, -1)
		if len(stamps) == 0 {
			continue
		}
		text := strings.TrimSpace(lrcStampRE.ReplaceAllString(line, ""))
		for _, m := range stamps {
			min, _ := strconv.Atoi(m[1])
			sec, _ := strconv.Atoi(m[2])
			frac := 0
			if m[3] != "" {
				raw := m[3]
				if len(raw) == 1 {
					raw += "00"
				} else if len(raw) == 2 {
					raw += "0"
				}
				frac, _ = strconv.Atoi(raw[:3])
			}
			out = append(out, LRCLine{TimeMS: (min*60+sec)*1000 + frac, Text: text})
		}
	}
	return out
}
