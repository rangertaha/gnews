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
			phrase, of := cutGlued(phrase)

			if acceptEntity(phrase, start, set) {
				typ, sure := classify(phrase, toks, start)
				if !sure && of { // "Carter Skalberg of Red Oak": a person from a town
					typ, sure = TypePerson, true
				}
				// A phrase with no evidence of what it is: German writes
				// every noun capitalised ("Bereichen Wasser"), and a run of
				// capitals is a heading ("STOP AND THINK"), not a name.
				if !sure && (lang == "de" || len(phrase) > 1 && allUpper(phrase)) {
					typ = ""
				}
				if typ != "" {
					name := strings.Join(phrase, " ")
					key := strings.ToLower(name)
					if a, ok := acc[key]; ok {
						a.count++
					} else {
						acc[key] = &accum{text: name, typ: typ, count: 1}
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

// classify assigns a coarse type using surface cues, and reports whether
// a cue decided it (sure) or it is a guess: a phrase with no cue is MISC,
// which the store merges into the entity of the same name it already
// has, of whatever type.
func classify(phrase, toks []string, start int) (string, bool) {
	t, sure := classifyCues(phrase, toks, start)
	return t, sure
}

func classifyCues(phrase, toks []string, start int) (string, bool) {
	whole := strings.Join(phrase, " ")
	// A country's name in any language: "Canada", "Estados Unidos".
	if isRegionName(whole) {
		return TypeLocation, true
	}
	// Organisation suffixes anywhere in the phrase.
	for _, w := range phrase {
		if _, ok := orgCues[strings.ToLower(strings.Trim(w, "."))]; ok {
			return TypeOrg, true
		}
	}
	// A street or road: "Fair St", "Maloney Rd", "Scenic Highway".
	if len(phrase) > 1 {
		if _, ok := streetWords[strings.ToLower(strings.Trim(phrase[len(phrase)-1], "."))]; ok {
			return TypeLocation, true
		}
	}
	// An event: a summit, a games, a war, an election.
	for _, w := range phrase {
		if _, ok := eventCues[strings.ToLower(w)]; ok {
			return TypeEvent, true
		}
	}
	// A personal title immediately before the phrase ⇒ person.
	if start > 0 && isPersonTitle(toks[start-1]) {
		return TypePerson, true
	}
	// A known place name.
	if _, ok := locationCues[strings.ToLower(whole)]; ok {
		return TypeLocation, true
	}
	for _, w := range phrase {
		if _, ok := locationCues[strings.ToLower(w)]; ok {
			return TypeLocation, true
		}
	}
	// Place-name openers: "Los Angeles", "San Francisco", "Port Sudan".
	if _, ok := placePrefixes[strings.ToLower(phrase[0])]; ok && len(phrase) > 1 {
		return TypeLocation, true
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
		return t, true
	}
	// Two or three plain capitalized words are a person's name when they
	// start with a given name ("Laura Smith"), or when a verb of speech
	// stands beside them ("Jennings said", "dijo Pérez").
	if n := len(phrase); n >= 2 && n <= 3 && noConnector(phrase) {
		if isGivenName(phrase[0]) || spoke(toks, start, start+n) {
			return TypePerson, true
		}
	}
	return TypeMisc, false
}

// spoke reports whether a verb of speech comes right after the phrase
// toks[start:end] or right before it.
func spoke(toks []string, start, end int) bool {
	if end < len(toks) && speechVerbs[strings.ToLower(toks[end])] {
		return true
	}
	return start > 0 && speechVerbs[strings.ToLower(toks[start-1])]
}

// speechVerbs say a person spoke, in the languages most sites write.
var speechVerbs = map[string]bool{
	"said": true, "says": true, "told": true, "added": true, "explained": true, "wrote": true, "asked": true,
	"dijo": true, "afirmó": true, "aseguró": true, "explicó": true, "señaló": true, "declaró": true,
	"sagte": true, "erklärte": true, "betonte": true, "sagt": true,
	"a": false, "déclare": true, "affirme": true, "explique": true, "estime": true,
	"disse": true, "afirmou": true, "ha": false, "detto": true, "dichiarato": true,
}

// cutGlued drops words glued onto the end of a name: a platform or
// network name after it ("Scottsdale Facebook", "Scott Jennings CNN"),
// words after a street's "St" or "Rd" (the abbreviation's dot did not end
// the sentence), and a place after "of" behind a two-word name ("Carter
// Skalberg of Red Oak"), for which of is true.
func cutGlued(phrase []string) ([]string, bool) {
	for k := 1; k < len(phrase)-1; k++ {
		if _, ok := streetWords[strings.ToLower(phrase[k])]; ok && len(phrase[k]) <= 4 {
			phrase = phrase[:k+1]
			break
		}
	}
	for len(phrase) > 1 {
		last := phrase[len(phrase)-1]
		lw := strings.ToLower(last)
		upperTail := len([]rune(last)) >= 2 && allUpper([]string{last}) && !allUpper(phrase[:len(phrase)-1])
		if !platforms[lw] && !upperTail {
			break
		}
		phrase = phrase[:len(phrase)-1]
	}
	if len(phrase) > 3 && strings.ToLower(phrase[2]) == "of" && !hasCue(phrase[:2]) {
		return phrase[:2], true
	}
	return phrase, false
}

// hasCue reports whether a word marks an organisation, place or event
// ("Royal Bank of Canada" is one name).
func hasCue(words []string) bool {
	for _, w := range words {
		lw := strings.ToLower(w)
		_, o := orgCues[lw]
		_, e := eventCues[lw]
		_, n := notPersonWords[lw]
		_, l := locationCues[lw]
		if o || e || n || l {
			return true
		}
	}
	return false
}

// allUpper reports whether every word is written in capitals.
func allUpper(words []string) bool {
	for _, w := range words {
		for _, r := range w {
			if unicode.IsLower(r) {
				return false
			}
		}
	}
	return true
}

// platforms are social networks and broadcasters that end up glued to a
// name from a credit line or a share bar.
var platforms = map[string]bool{
	"facebook": true, "instagram": true, "twitter": true, "tiktok": true, "youtube": true, "linkedin": true,
	"whatsapp": true, "telegram": true, "threads": true, "bluesky": true, "snapchat": true, "pinterest": true,
	"cnn": true, "bbc": true, "msnbc": true, "fox": true, "abc": true, "nbc": true, "cbs": true, "npr": true,
}

// streetWords end the name of a street or road.
var streetWords = map[string]struct{}{
	"st": {}, "rd": {}, "ave": {}, "av": {}, "blvd": {}, "hwy": {}, "highway": {}, "road": {}, "lane": {},
	"ln": {}, "drive": {}, "parkway": {}, "pkwy": {}, "boulevard": {}, "freeway": {}, "expressway": {},
	"calle": {}, "avenida": {}, "rua": {}, "straße": {}, "strasse": {}, "rue": {}, "via": {},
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
	"aerospace": {}, "therapeutics": {}, "pharmaceuticals": {}, "pharma": {}, "airlines": {}, "airways": {},
	"motors": {}, "bancorp": {}, "ventures": {}, "studios": {}, "records": {}, "entertainment": {},
	"library": {}, "township": {}, "courant": {}, "museum": {}, "academy": {}, "clinic": {}, "orchestra": {},
	"theatre": {}, "theater": {}, "airport": {}, "corporación": {}, "universidad": {}, "ministerio": {},
	"gobierno": {}, "partido": {}, "banco": {}, "grupo": {}, "ayuntamiento": {}, "policía": {},
	"universität": {}, "ministerium": {}, "partei": {}, "verein": {}, "gmbh": {}, "ag": {},
	"ministère": {}, "université": {}, "assemblée": {}, "conseil": {}, "parti": {}, "sa": {}, "srl": {},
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
	lw := strings.ToLower(strings.Trim(w, "."))
	if _, ok := personTitles[lw]; ok {
		return true
	}
	// German compounds: "Justizminister", "Kommissionspräsidentin".
	for _, suf := range titleSuffixes {
		if strings.HasSuffix(lw, suf) && len(lw) > len(suf)+2 {
			return true
		}
	}
	return false
}

var titleSuffixes = []string{"minister", "ministerin", "präsident", "präsidentin", "kanzler", "kanzlerin",
	"sprecher", "sprecherin", "bürgermeister", "bürgermeisterin", "chef", "chefin", "vorsitzende", "vorsitzender"}

// personTitles are honorifics/titles that precede a person's name.
var personTitles = map[string]struct{}{
	"mr": {}, "mrs": {}, "ms": {}, "miss": {}, "dr": {}, "prof": {},
	"president": {}, "senator": {}, "sen": {}, "governor": {}, "gov": {},
	"representative": {}, "rep": {}, "secretary": {}, "minister": {},
	"chancellor": {}, "mayor": {}, "judge": {}, "justice": {}, "general": {},
	"captain": {}, "colonel": {}, "sir": {}, "dame": {}, "lord": {}, "lady": {},
	"king": {}, "queen": {}, "prince": {}, "princess": {}, "pope": {},
	"ceo": {}, "cfo": {}, "cto": {}, "chairman": {}, "director": {},
	"coroner": {}, "sheriff": {}, "deputy": {}, "sergeant": {}, "sgt": {}, "lieutenant": {}, "lt": {},
	"officer": {}, "detective": {}, "det": {}, "inspector": {}, "constable": {}, "trooper": {}, "chief": {},
	"attorney": {}, "councilmember": {}, "councilman": {}, "councilwoman": {}, "councillor": {}, "councilor": {},
	"commissioner": {}, "superintendent": {}, "spokesperson": {}, "spokesman": {}, "spokeswoman": {},
	"ambassador": {}, "premier": {}, "coach": {}, "trustee": {}, "alderman": {}, "supervisor": {},
	"presidente": {}, "presidenta": {}, "ministro": {}, "ministra": {}, "alcalde": {}, "alcaldesa": {}, //nolint:misspell // Spanish titles
	"secretario": {}, "secretaria": {}, "diputado": {}, "diputada": {}, "senador": {}, "senadora": {},
	"gobernador": {}, "gobernadora": {}, "ministre": {}, "président": {}, "présidente": {}, "maire": {},
	"député": {}, "députée": {}, "bundeskanzler": {}, "bundeskanzlerin": {}, "senatore": {}, "sindaco": {},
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
