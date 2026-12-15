// SPDX-License-Identifier: MIT

package nlp

import (
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/rangertaha/newspaper/internal/stopwords"
)

// Entity is a named entity with a coarse type and occurrence count.
type Entity struct {
	Text  string
	Type  string // PERSON, ORG, LOCATION, MISC
	Count int
}

// Entity type constants.
const (
	TypePerson   = "PERSON"
	TypeOrg      = "ORG"
	TypeLocation = "LOCATION"
	TypeMisc     = "MISC"
)

// wordToken matches a dotted abbreviation (U.S., U.N.) or a single word,
// allowing an internal apostrophe (O'Brien).
var wordToken = regexp.MustCompile(`(?:\p{Lu}\.){2,}|[\p{L}\p{N}]+(?:['’][\p{L}\p{N}]+)*`)

// Entities performs heuristic, train-free named-entity recognition.
//
// The method: within each sentence, find maximal runs of Capitalized words
// (optionally joined by small connectors like "of"/"de"), treat each run as a
// candidate proper-noun phrase, and classify it by surface cues: organisation
// suffixes (Inc, University), personal titles (Mr, President), and a small
// location gazetteer. It will not match lowercase entities and may miss or
// over-merge at sentence starts; it is a pragmatic baseline, not a statistical
// model. The EntityRecognizer seam lets callers swap in something heavier.
func Entities(text, lang string) []Entity {
	set := stopwords.For(lang)

	type accum struct {
		text  string
		typ   string
		count int
	}
	acc := map[string]*accum{}

	for _, sentence := range SplitSentences(text) {
		toks := wordToken.FindAllString(sentence, -1)
		for i := 0; i < len(toks); {
			if !isCapitalized(toks[i]) {
				i++
				continue
			}

			// Extend the phrase over adjacent capitalized words and connectors.
			start := i
			phrase := []string{toks[i]}
			j := i + 1
			for j < len(toks) {
				if isCapitalized(toks[j]) {
					phrase = append(phrase, toks[j])
					j++
					continue
				}
				if isConnector(toks[j]) && j+1 < len(toks) && isCapitalized(toks[j+1]) {
					phrase = append(phrase, toks[j])
					j++
					continue
				}
				break
			}

			before := len(phrase)
			phrase = trimLeadingDeterminers(phrase)
			start += before - len(phrase) // keep start at phrase[0]
			// "Mr Jones" is the entity "Jones"; classify sees the title
			// just before it and calls it a person.
			for len(phrase) > 1 && isPersonTitle(phrase[0]) {
				phrase = phrase[1:]
				start++
			}

			if acceptEntity(phrase, start, set) {
				name := strings.Join(phrase, " ")
				key := strings.ToLower(name)
				if a, ok := acc[key]; ok {
					a.count++
				} else {
					acc[key] = &accum{
						text:  name,
						typ:   classify(phrase, toks, start),
						count: 1,
					}
				}
			}
			if j <= start {
				j = start + 1
			}
			i = j
		}
	}

	out := make([]Entity, 0, len(acc))
	for _, a := range acc {
		out = append(out, Entity{Text: a.text, Type: a.typ, Count: a.count})
	}
	// Most frequent first, then alphabetical for determinism.
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Text < out[j].Text
	})
	return out
}

// acceptEntity filters candidate phrases to reduce false positives. Multiword
// phrases are kept; a single capitalized word is kept only when it is not at the
// sentence start (where any word is capitalized) and is not a stopword.
func acceptEntity(phrase []string, start int, set *stopwords.Set) bool {
	// Reject phrases made entirely of stopwords (e.g. "The Of").
	allStop := true
	for _, w := range phrase {
		if !set.Has(strings.ToLower(w)) {
			allStop = false
			break
		}
	}
	if allStop {
		return false
	}

	if len(phrase) == 1 {
		w := phrase[0]
		if start == 0 {
			return false // sentence-initial single capital is unreliable
		}
		if len([]rune(w)) < 2 || set.Has(strings.ToLower(w)) {
			return false
		}
		if _, cal := calendarWords[strings.ToLower(w)]; cal {
			return false // weekday/month, not a useful entity
		}
	}
	return true
}

// classify assigns a coarse type using surface cues.
func classify(phrase, toks []string, start int) string {
	// Organisation suffixes anywhere in the phrase.
	for _, w := range phrase {
		if _, ok := orgCues[strings.ToLower(strings.Trim(w, "."))]; ok {
			return TypeOrg
		}
	}
	// A personal title immediately before the phrase ⇒ person.
	if start > 0 {
		if _, ok := personTitles[strings.ToLower(strings.Trim(toks[start-1], "."))]; ok {
			return TypePerson
		}
	}
	// A known place name.
	if _, ok := locationCues[strings.ToLower(strings.Join(phrase, " "))]; ok {
		return TypeLocation
	}
	for _, w := range phrase {
		if _, ok := locationCues[strings.ToLower(w)]; ok {
			return TypeLocation
		}
	}
	// Two or three plain capitalized tokens with no connector look like a name.
	if n := len(phrase); n >= 2 && n <= 3 && noConnector(phrase) {
		return TypePerson
	}
	return TypeMisc
}

func noConnector(phrase []string) bool {
	for _, w := range phrase {
		if isConnector(w) {
			return false
		}
	}
	return true
}

// determiners are leading words a capitalized phrase may start with but which
// are not part of the entity name (e.g. "The", "By" in a byline).
var determiners = map[string]struct{}{
	"the": {}, "a": {}, "an": {}, "by": {},
}

// trimLeadingDeterminers removes leading determiner/byline words so "The
// Riverside Coalition" → "Riverside Coalition" and "By Jane Reporter" →
// "Jane Reporter". It never trims the phrase to empty.
func trimLeadingDeterminers(phrase []string) []string {
	for len(phrase) > 1 {
		if _, ok := determiners[strings.ToLower(phrase[0])]; !ok {
			break
		}
		phrase = phrase[1:]
	}
	return phrase
}

func isCapitalized(tok string) bool {
	for _, r := range tok {
		return unicode.IsUpper(r) && unicode.IsLetter(r)
	}
	return false
}

// connectors are lowercase words that may appear inside a proper-noun phrase
// (e.g. "Bank of America", "Ludwig van Beethoven"). "and"/"the" are excluded to
// avoid merging two distinct entities.
var connectors = map[string]struct{}{
	"of": {}, "&": {}, "de": {}, "del": {}, "da": {}, "di": {},
	"van": {}, "von": {}, "der": {}, "la": {}, "le": {}, "du": {},
	"dos": {}, "das": {}, "bin": {}, "al": {},
}

func isConnector(tok string) bool {
	_, ok := connectors[strings.ToLower(tok)]
	return ok
}

// orgCues are tokens that strongly imply an organisation.
var orgCues = map[string]struct{}{
	"inc": {}, "incorporated": {}, "corp": {}, "corporation": {}, "co": {},
	"company": {}, "ltd": {}, "limited": {}, "llc": {}, "plc": {}, "group": {},
	"holdings": {}, "partners": {}, "associates": {}, "association": {},
	"university": {}, "college": {}, "institute": {}, "foundation": {},
	"commission": {}, "department": {}, "agency": {}, "bureau": {}, "bank": {},
	"ministry": {}, "council": {}, "committee": {}, "board": {}, "fund": {},
	"systems": {}, "technologies": {}, "labs": {}, "laboratories": {},
	"coalition": {}, "alliance": {}, "federation": {}, "union": {},
	"society": {}, "party": {}, "league": {}, "authority": {}, "network": {},
	"times": {}, "post": {}, "journal": {}, "gazette": {}, "press": {},
}

// calendarWords are weekday/month names that capitalize like proper nouns but
// are not useful named entities; we drop them as single-token candidates.
var calendarWords = map[string]struct{}{
	"monday": {}, "tuesday": {}, "wednesday": {}, "thursday": {}, "friday": {},
	"saturday": {}, "sunday": {}, "january": {}, "february": {}, "march": {},
	"april": {}, "may": {}, "june": {}, "july": {}, "august": {},
	"september": {}, "october": {}, "november": {}, "december": {},
	"jan": {}, "feb": {}, "apr": {}, "jun": {}, "jul": {}, "aug": {},
	"sep": {}, "sept": {}, "oct": {}, "nov": {}, "dec": {},
	"mon": {}, "tue": {}, "tues": {}, "wed": {}, "thu": {}, "thurs": {}, "fri": {},
}

func isPersonTitle(w string) bool {
	_, ok := personTitles[strings.ToLower(strings.Trim(w, "."))]
	return ok
}

// personTitles are honorifics/titles that precede a person's name.
var personTitles = map[string]struct{}{
	"mr": {}, "mrs": {}, "ms": {}, "miss": {}, "dr": {}, "prof": {},
	"president": {}, "senator": {}, "sen": {}, "governor": {}, "gov": {},
	"representative": {}, "rep": {}, "secretary": {}, "minister": {},
	"chancellor": {}, "mayor": {}, "judge": {}, "justice": {}, "general": {},
	"captain": {}, "colonel": {}, "sir": {}, "dame": {}, "lord": {}, "lady": {},
	"king": {}, "queen": {}, "prince": {}, "princess": {}, "pope": {},
	"ceo": {}, "cfo": {}, "cto": {}, "chairman": {}, "director": {},
}

// locationCues is a tiny gazetteer of common place names. It is intentionally
// small; extend it (or supply a custom EntityRecognizer) for better coverage.
var locationCues = map[string]struct{}{
	"america": {}, "united states": {}, "usa": {}, "u.s.": {}, "uk": {}, "u.k.": {},
	"united kingdom": {}, "england": {}, "scotland": {}, "wales": {},
	"ireland": {}, "france": {}, "germany": {}, "spain": {}, "italy": {},
	"portugal": {}, "russia": {}, "china": {}, "japan": {}, "india": {},
	"canada": {}, "mexico": {}, "brazil": {}, "australia": {}, "africa": {},
	"europe": {}, "asia": {}, "london": {}, "paris": {}, "berlin": {},
	"madrid": {}, "rome": {}, "moscow": {}, "beijing": {}, "tokyo": {},
	"washington": {}, "york": {}, "california": {}, "texas": {},
}
