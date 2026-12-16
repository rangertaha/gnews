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
	// Mastheads: "The Straits Times", "DER SPIEGEL", "Fox News Digital".
	"times": true, "post": true, "journal": true, "gazette": true, "herald": true, "tribune": true,
	"telegraph": true, "chronicle": true, "spiegel": true, "digital": true, "daily": true,
	"observer": true, "magazine": true, "radio": true, "tv": true, "television": true,
	"broadcasting": true, "zeitung": true, "monde": true, "online": true,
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
	key := masthead // "The Straits Times" in a byline is "Straits Times" in the text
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
			// The byline knows better than the text's guess: "Fox News
			// Digital" read as three names is an organisation.
			if ents[i].Type == "MISC" || typ == "ORG" && ents[i].Type == "PERSON" {
				ents[i].Type = typ
			}
			return
		}
		index[k] = len(ents)
		ents = append(ents, Entity{Text: name, Type: typ, Count: 1, Role: role})
	}
	pub := masthead(publisher)
	for _, a := range authors {
		typ := BylineType(a)
		if pub != "" && masthead(a) == pub {
			typ = "ORG" // the byline names the publisher itself
		}
		add(a, typ, "author")
	}
	for _, a := range orgAuthors {
		add(a, "ORG", "author")
	}
	add(publisher, "ORG", "publisher")
	return ents
}

// masthead is a publication's name reduced for comparison: lower case,
// without a leading article ("The Straits Times", "DER SPIEGEL").
func masthead(name string) string {
	ws := strings.Fields(strings.ToLower(name))
	if len(ws) > 1 {
		switch ws[0] {
		case "the", "der", "die", "das", "le", "la", "les", "el", "il", "lo", "de":
			ws = ws[1:]
		}
	}
	return strings.Join(ws, " ")
}
