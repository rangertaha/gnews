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
	Type  string // PERSON, ORG, LOCATION, EVENT, MISC
	Count int
}

// Entity type constants.
const (
	TypePerson   = "PERSON"
	TypeOrg      = "ORG"
	TypeLocation = "LOCATION"
	TypeEvent    = "EVENT"
	TypeMisc     = "MISC"
)

// wordToken matches a dotted abbreviation (U.S., U.N.) or a single word,
// allowing an internal apostrophe (O'Brien).
var wordToken = regexp.MustCompile(`(?:\p{Lu}\.){2,}|[\p{L}\p{N}]+(?:['’][\p{L}\p{N}]+)*`)

// phraseBreaks end a name: "Facebook, Instagram and TikTok" is three
// names, not one, and "Sports | Weather" is two.
const phraseBreaks = ",;:|/\\()[]{}\"“”«»•·–—…!?\t"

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
	lower := lowercaseWords(text) // words the text also writes in lower case

	for _, sentence := range SplitSentences(text) {
		spans := wordToken.FindAllStringIndex(sentence, -1)
		toks := make([]string, len(spans))
		brk := make([]bool, len(spans)) // punctuation between this word and the one before
		for k, sp := range spans {
			toks[k] = sentence[sp[0]:sp[1]]
			if k > 0 {
				brk[k] = strings.ContainsAny(sentence[spans[k-1][1]:sp[0]], phraseBreaks)
			}
		}
		for i := 0; i < len(toks); {
			if !isCapitalized(toks[i]) {
				i++
				continue
			}

			// Extend the phrase over adjacent capitalized words and connectors.
			start := i
			phrase := []string{toks[i]}
			j := i + 1
			for j < len(toks) && !possessive(phrase[len(phrase)-1]) && !brk[j] { // "Trump’s G20" is two things
				if isCapitalized(toks[j]) {
					phrase = append(phrase, toks[j])
					j++
					continue
				}
				if isConnector(toks[j]) && j+1 < len(toks) && !brk[j+1] && isCapitalized(toks[j+1]) {
					phrase = append(phrase, toks[j])
					j++
					continue
				}
				break
			}

			// Leading words that are not part of the name: a determiner or
			// byline "By"; a call to action ("Get", "Logoff"); or, at the
			// start of a sentence, a stopword or a word the text also writes
			// in lower case ("However Trump", "Seul Donald Trump").
			for len(phrase) > 1 {
				w := strings.ToLower(phrase[0])
				_, det := determiners[w]
				_, cta := callsToAction[w]
				// The text writing the rest on its own more often than with
				// this word ("Trump" against "However Trump") keeps "New
				// York" and "Le Monde" whole; other stopwords ("In") go.
				alone := strings.Count(text, strings.Join(phrase[1:], " ")) > strings.Count(text, strings.Join(phrase, " "))
				opener := start == 0 && (set.Has(w) && !isConnector(w) || (lower[w] || set.Has(w)) && alone)
				if !det && !cta && !opener {
					break
				}
				phrase = phrase[1:]
				start++
			}
			// "Mr Jones" is the entity "Jones", and so is "G20 Mr Jones":
			// the name starts after its last title; classify sees the title
			// just before it and calls it a person.
			for k := len(phrase) - 2; k >= 0; k-- {
				if isPersonTitle(phrase[k]) {
					start += k + 1
					phrase = phrase[k+1:]
					// "Secretary of State Marco Rubio": the title goes on
					// with "of State"; the name is its last two words.
					if len(phrase) > 2 && isConnector(phrase[0]) {
						start += len(phrase) - 2
						phrase = phrase[len(phrase)-2:]
					}
					break
				}
			}
			if n := len(phrase) - 1; possessive(phrase[n]) {
				phrase[n] = trimPossessive(phrase[n])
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
	// Credits, promotions and page furniture: "Getty Images", "Independent
	// Membership", "Sign Up".
	for _, w := range phrase {
		if _, ok := boilerplateWords[strings.ToLower(w)]; ok {
			return false
		}
	}

	if len(phrase) == 1 {
		w := phrase[0]
		lw := strings.ToLower(w)
		_, oc := orgCues[lw]
		_, ec := eventCues[lw]
		_, nc := notPersonWords[lw]
		if (oc || ec || nc) && !knownSingle[lw] { // "Department", "Group", "War", "Court" alone
			return false
		}
		if start == 0 {
			return false // sentence-initial single capital is unreliable
		}
		if len([]rune(w)) < 2 || set.Has(strings.ToLower(w)) {
			return false
		}
		// A two-letter capital ("ST" of "Get ST") is a name only when
		// known: UK, US, EU, UN.
		if len([]rune(w)) == 2 && !knownShort[strings.ToLower(w)] {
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
	// An event: a summit, a games, a war, an election.
	for _, w := range phrase {
		if _, ok := eventCues[strings.ToLower(w)]; ok {
			return TypeEvent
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
	// Place-name openers: "Los Angeles", "San Francisco", "Port Sudan".
	if _, ok := placePrefixes[strings.ToLower(phrase[0])]; ok && len(phrase) > 1 {
		return TypeLocation
	}
	// Place and institution words: "Middle East", "Red Sea", "Supreme
	// Court", "White House".
	for k, w := range phrase {
		lw := strings.ToLower(w)
		t, ok := notPersonWords[lw]
		if !ok {
			continue
		}
		// A direction makes a place in front ("North Korea", "West Bank")
		// or after Middle, Far, Near; "Kanye West" is a person.
		if _, dir := directions[lw]; dir && k == len(phrase)-1 && k > 0 {
			if _, mid := middles[strings.ToLower(phrase[k-1])]; !mid {
				continue
			}
		}
		return t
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
	"news": {}, "digital": {}, "media": {}, "radio": {}, "tv": {}, "television": {},
	"broadcasting": {}, "magazine": {}, "herald": {}, "tribune": {}, "daily": {},
	"weekly": {}, "observer": {}, "telegraph": {}, "chronicle": {}, "reuters": {},
	"spiegel": {}, "zeitung": {}, "monde": {}, "pais": {}, "euronews": {},
}

// eventCues are words that make a phrase an event.
var eventCues = map[string]struct{}{
	"summit": {}, "olympics": {}, "olympic": {}, "games": {}, "cup": {}, "championship": {},
	"championships": {}, "war": {}, "election": {}, "elections": {}, "conference": {},
	"festival": {}, "awards": {}, "prix": {}, "expo": {}, "marathon": {}, "tournament": {},
	"biennale": {}, "fair": {}, "referendum": {}, "primary": {}, "primaries": {}, "gala": {},
	"cop28": {}, "cop29": {}, "cop30": {}, "cop31": {}, "g7": {}, "g20": {},
	"year": {}, "christmas": {}, "easter": {}, "ramadan": {}, "eid": {}, "thanksgiving": {}, "hanukkah": {},
	"diwali": {}, "carnival": {},
}

// callsToAction are words of links and buttons that end up in front of a
// name ("Get ST", "Logoff Donald Trump").
var callsToAction = map[string]struct{}{
	"get": {}, "read": {}, "watch": {}, "listen": {}, "subscribe": {}, "sign": {}, "follow": {},
	"download": {}, "click": {}, "share": {}, "join": {}, "register": {}, "login": {}, "logoff": {},
	"logout": {}, "log": {}, "more": {}, "see": {}, "view": {}, "explore": {}, "advertisement": {},
}

// boilerplateWords mark a phrase as page furniture, not a name.
var boilerplateWords = map[string]struct{}{
	"membership": {}, "subscription": {}, "subscriptions": {}, "subscriber": {}, "subscribers": {},
	"newsletter": {}, "newsletters": {}, "images": {}, "photo": {}, "photos": {}, "photograph": {},
	"getty": {}, "shutterstock": {}, "cookies": {}, "cookie": {}, "advertisement": {}, "sponsored": {},
	"copyright": {}, "login": {}, "logoff": {}, "logout": {}, "podcast": {}, "podcasts": {},
	"konto": {}, "account": {}, "abo": {}, "abonnement": {}, "anmelden": {}, "abonnieren": {},
}

// notPersonWords make a phrase a place or an institution, not a person.
var notPersonWords = map[string]string{
	"east": TypeLocation, "west": TypeLocation, "north": TypeLocation, "south": TypeLocation,
	"sea": TypeLocation, "ocean": TypeLocation, "river": TypeLocation, "island": TypeLocation,
	"islands": TypeLocation, "valley": TypeLocation, "mountains": TypeLocation, "lake": TypeLocation,
	"bay": TypeLocation, "coast": TypeLocation, "gulf": TypeLocation, "strait": TypeLocation,
	"peninsula": TypeLocation, "city": TypeLocation, "county": TypeLocation, "province": TypeLocation,
	"region": TypeLocation, "republic": TypeLocation, "kingdom": TypeLocation, "street": TypeLocation,
	"avenue": TypeLocation, "square": TypeLocation, "airport": TypeLocation, "states": TypeLocation,
	"court": TypeOrg, "house": TypeOrg, "senate": TypeOrg, "congress": TypeOrg, "parliament": TypeOrg,
	"police": TypeOrg, "army": TypeOrg, "navy": TypeOrg, "forces": TypeOrg, "office": TypeOrg,
	"hospital": TypeOrg, "school": TypeOrg, "church": TypeOrg, "palace": TypeOrg, "assembly": TypeOrg,
	"cabinet": TypeOrg, "government": TypeOrg, "administration": TypeOrg, "club": TypeOrg,
}

var (
	placePrefixes = map[string]struct{}{"los": {}, "las": {}, "san": {}, "santa": {}, "são": {}, "sao": {},
		"port": {}, "fort": {}, "cape": {}, "rio": {}, "puerto": {}, "costa": {}, "sri": {}, "hong": {},
		"tel": {}, "abu": {}, "kuala": {}, "buenos": {}, "saudi": {}}
	directions = map[string]struct{}{"east": {}, "west": {}, "north": {}, "south": {}}
	middles    = map[string]struct{}{"middle": {}, "far": {}, "near": {}}
)

// knownSingle are cue words that are names on their own.
var knownSingle = map[string]bool{"congress": true, "parliament": true, "senate": true, "reuters": true, "euronews": true}

// possessive reports whether a word ends in 's or ’s.
func possessive(w string) bool { return strings.HasSuffix(w, "'s") || strings.HasSuffix(w, "’s") }

func trimPossessive(w string) string {
	return strings.TrimSuffix(strings.TrimSuffix(w, "'s"), "’s")
}

// knownShort are the two-letter names kept as entities.
var knownShort = map[string]bool{
	"uk": true, "us": true, "eu": true, "un": true, "nz": true,
}

// lowercaseWords is the set of words text writes in lower case at least
// once: a capitalised one of these at a sentence's start is not a name.
func lowercaseWords(text string) map[string]bool {
	out := map[string]bool{}
	for _, w := range wordToken.FindAllString(text, -1) {
		if r := []rune(w); len(r) > 0 && unicode.IsLower(r[0]) {
			out[w] = true
		}
	}
	return out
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
