package hub

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

var words = regexp.MustCompile(`[^\s_-]+`)

// shortNames is for tables and legends, where there is little room. It leaves short names alone and takes those words out
// of longer ones that another machine has at the same end: "Studio North" and "Studio South" become "North" and "South",
// "Media Server" and "Game Server" become "Media" and "Game", "proxmox-node-01" and "proxmox-node-02" become "node-01"
// and "node-02".
func shortNames(names []string) []string {
	const enough = 8
	at := make([][][]int, len(names)) // where the words of each name begin and end
	for i, name := range names {
		at[i] = words.FindAllStringIndex(name, -1)
	}
	word := func(i, k int) string { return names[i][at[i][k][0]:at[i][k][1]] }
	// shared tells whether another name has the same k words at the beginning, or at the end.
	shared := func(i, k int, end bool) bool {
		for j := range names {
			same := i != j && len(at[j]) >= k
			for w := 0; same && w < k; w++ {
				a, b := w, w
				if end {
					a, b = len(at[i])-1-w, len(at[j])-1-w
				}
				same = strings.EqualFold(word(i, a), word(j, b))
			}
			if same {
				return true
			}
		}
		return false
	}
	out := append([]string{}, names...)
	for i, name := range names {
		first, last := 0, len(at[i])-1
		try := func(f, l int, k int, end bool) bool {
			if f > l || utf8.RuneCountInString(out[i]) <= enough || !shared(i, k, end) {
				return false
			}
			rest := name[at[i][f][0]:at[i][l][1]]
			if !strings.ContainsFunc(rest, unicode.IsLetter) { // "Node 1" and "Node 2" must not become "1" and "2"
				return false
			}
			first, last, out[i] = f, l, rest
			return true
		}
		for try(first+1, last, first+1, false) {
		}
		for try(first, last-1, len(at[i])-last, true) {
		}
	}
	count := map[string]int{}
	for _, s := range out {
		count[s]++
	}
	for i, s := range out {
		if count[s] > 1 { // now two have the same name: better too long than wrong
			out[i] = names[i]
		}
	}
	return out
}
