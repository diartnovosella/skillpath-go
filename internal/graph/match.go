package graph

import (
	"cmp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// aliases maps common spellings to the exact skill name in the graph. Plain
// "go" is too common an English word, so only phrases that clearly mean the
// language are listed.
var aliases = map[string]string{
	"golang": "Golang", "go developer": "Golang", "go backend": "Golang",
	"go engineer": "Golang", "learn go": "Golang", "in go": "Golang",
	"with go": "Golang", "using go": "Golang", "go services": "Golang",
	"go api": "Golang", "go apis": "Golang", "go microservices": "Golang",
	"postgres": "PostgreSQL", "k8s": "Kubernetes", "node": "Node.js",
	"nodejs": "Node.js", "react": "React.js", "reactjs": "React.js",
	"vue": "Vue.js", "vuejs": "Vue.js", "nextjs": "Next.js", "nestjs": "Nest.js",
	"express": "Express.js", "js": "JavaScript", "ts": "TypeScript",
	"gcp": "Google Cloud", "mongo": "MongoDB", "power bi": "Microsoft Power BI",
	"s3": "AWS S3", "lambda": "AWS Lambda", "dotnet": ".NET", "csharp": "C#",
	"rest": "REST API", "restful": "REST API", "llm": "AI Engineering",
	"llms": "AI Engineering", "ml": "Machine Learning", "tailwindcss": "Tailwind",
	"openai": "OpenAI API", "shell": "Bash", "ci/cd": "GitHub Actions",
}

// Match finds the skills mentioned in free text by name or common alias,
// ignoring case. Longer names win over shorter ones that overlap them
// ("React Native" over "React"). Ids are returned in order of first mention,
// without duplicates. It is the rule-based fallback for the LLM features.
func (g *Graph) Match(text string) []int {
	type term struct {
		text string
		id   int
	}
	terms := make([]term, 0, len(g.skills)+len(aliases))
	for _, s := range g.skills {
		terms = append(terms, term{normalize(s.Name), s.ID})
	}
	for alias, name := range aliases {
		if s, ok := g.ByName(name); ok {
			terms = append(terms, term{alias, s.ID})
		}
	}
	slices.SortFunc(terms, func(a, b term) int {
		if c := cmp.Compare(len(b.text), len(a.text)); c != 0 {
			return c
		}
		return cmp.Compare(a.text, b.text)
	})

	hay := []byte(strings.ToLower(text))
	first := map[int]int{} // skill id -> first position
	for _, t := range terms {
		for from := 0; from < len(hay); {
			i := strings.Index(string(hay[from:]), t.text)
			if i < 0 {
				break
			}
			start, end := from+i, from+i+len(t.text)
			if isBoundary(hay, start-1) && isBoundary(hay, end) {
				if pos, seen := first[t.id]; !seen || start < pos {
					first[t.id] = start
				}
				for k := start; k < end; k++ {
					hay[k] = ' ' // mask so shorter terms cannot match inside
				}
			}
			from = end
		}
	}

	ids := make([]int, 0, len(first))
	for id := range first {
		ids = append(ids, id)
	}
	slices.SortFunc(ids, func(a, b int) int {
		return cmp.Or(cmp.Compare(first[a], first[b]), cmp.Compare(a, b))
	})
	return ids
}

// isBoundary reports whether position i is outside the text or not part of a
// word (a letter or digit).
func isBoundary(b []byte, i int) bool {
	if i < 0 || i >= len(b) {
		return true
	}
	r, _ := utf8.DecodeRune(b[i:])
	if r == utf8.RuneError {
		// i may point into the middle of a multi-byte rune; look back.
		r, _ = utf8.DecodeLastRune(b[:i+1])
	}
	return !unicode.IsLetter(r) && !unicode.IsDigit(r)
}
