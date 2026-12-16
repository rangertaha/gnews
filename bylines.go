// SPDX-License-Identifier: MIT

package newspaper

import "strings"

// orgByline words mark a byline that names an organisation rather than a
// person: a wire agency, a desk, a staff credit.
var orgByline = map[string]bool{
	"press": true, "reuters": true, "staff": true, "newsroom": true, "editorial": true, "desk": true,
	"agency": true, "team": true, "editors": true, "news": true, "media": true, "afp": true, "ap": true,
	"bloomberg": true, "xinhua": true, "dpa": true, "wire": true, "service": true, "bureau": true,
	"board": true, "reporters": true, "correspondents": true, "network": true, "group": true,
	"associated": true, "efe": true, "ansa": true, "pa": true, "upi": true, "tass": true, "kyodo": true,
}

// BylineType is the entity type of a byline: ORG for one naming an
// organisation ("Associated Press", "Reuters Staff", "Newsroom"), PERSON
// otherwise.
func BylineType(name string) string {
	for _, w := range strings.FieldsFunc(strings.ToLower(name), func(r rune) bool {
		return r == ' ' || r == '-' || r == '.' || r == ',' || r == '/' || r == '&'
	}) {
		if orgByline[w] {
			return "ORG"
		}
	}
	return "PERSON"
}

// WithBylines adds an article's authors and publisher to the entities its
// text mentions, with their roles: an author already mentioned in the text
// keeps its count and takes the role.
func WithBylines(ents []Entity, authors, orgAuthors []string, publisher string) []Entity {
	key := func(s string) string { return strings.Join(strings.Fields(strings.ToLower(s)), " ") }
	index := map[string]int{}
	for i, e := range ents {
		index[key(e.Text)] = i
	}
	add := func(name, typ, role string) {
		name = strings.TrimSpace(name)
		if name == "" {
			return
		}
		k := key(name)
		if i, ok := index[k]; ok {
			if ents[i].Role == "" || role == "author" {
				ents[i].Role = role
			}
			if ents[i].Type == "MISC" {
				ents[i].Type = typ
			}
			return
		}
		index[k] = len(ents)
		ents = append(ents, Entity{Text: name, Type: typ, Count: 1, Role: role})
	}
	for _, a := range authors {
		add(a, BylineType(a), "author")
	}
	for _, a := range orgAuthors {
		add(a, "ORG", "author")
	}
	add(publisher, "ORG", "publisher")
	return ents
}
