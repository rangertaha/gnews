// SPDX-License-Identifier: MIT

// Package iptc holds the IPTC Media Topics, the news industry's subject
// taxonomy: about a thousand topics in up to six levels under 17 top-level
// ones, with labels in English, French, German and Spanish.
//
// The data is mediatopics.json, made from IPTC's
// https://cv.iptc.org/newscodes/mediatopic/ (retired topics left out).
// Media Topics © IPTC, International Press Telecommunications Council,
// https://iptc.org, licensed under CC BY 4.0,
// https://creativecommons.org/licenses/by/4.0/.
package iptc

import (
	_ "embed"
	"encoding/json"
	"strings"
	"sync"
)

//go:embed mediatopics.json
var data []byte

// Topic is one Media Topic.
type Topic struct {
	Code       string            `json:"code"`   // e.g. "11000000"; the qcode is "medtop:" + Code
	Parent     string            `json:"parent"` // "" for a top-level topic
	Level      int               `json:"level"`  // 1 for a top-level topic
	Label      map[string]string `json:"label"`  // by language: en, fr, de, es
	Definition string            `json:"definition"`
}

// Name is the topic's label in lang, else its English one.
func (t *Topic) Name(lang string) string {
	if l := t.Label[lang]; l != "" {
		return l
	}
	return t.Label["en"]
}

type taxonomy struct {
	Released string  `json:"released"`
	Topics   []Topic `json:"topics"`
	byCode   map[string]*Topic
}

var load = sync.OnceValue(func() *taxonomy {
	var t taxonomy
	if err := json.Unmarshal(data, &t); err != nil {
		panic("iptc: bad embedded data: " + err.Error())
	}
	t.byCode = make(map[string]*Topic, len(t.Topics))
	for i := range t.Topics {
		t.byCode[t.Topics[i].Code] = &t.Topics[i]
	}
	return &t
})

// Topics returns every Media Topic, ordered by code.
func Topics() []Topic { return load().Topics }

// Released is the date IPTC released this version of the taxonomy.
func Released() string { return load().Released }

// Get returns the topic with code, if there is one.
func Get(code string) (*Topic, bool) {
	t, ok := load().byCode[code]
	return t, ok
}

// Path returns code's topic and its ancestors, top-level first.
func Path(code string) []*Topic {
	var out []*Topic
	for t, ok := Get(code); ok; t, ok = Get(t.Parent) {
		out = append([]*Topic{t}, out...)
		if t.Parent == "" {
			break
		}
	}
	return out
}

// Text is what a topic is matched on: its English label, its parents'
// labels and its definition, e.g. "politics > election: The process …".
func (t *Topic) Text() string {
	s := ""
	for i, p := range Path(t.Code) {
		if i > 0 {
			s += " > "
		}
		s += p.Label["en"]
	}
	if t.Definition != "" {
		s += ": " + t.Definition
	}
	return s
}

// Find resolves a topic from its code ("20000763"), qcode
// ("medtop:20000763") or label in any language, case ignored ("election").
func Find(s string) (*Topic, bool) {
	s = strings.TrimSpace(s)
	if t, ok := Get(strings.TrimPrefix(s, "medtop:")); ok {
		return t, true
	}
	tx := load()
	for i := range tx.Topics {
		for _, l := range tx.Topics[i].Label {
			if strings.EqualFold(l, s) {
				return &tx.Topics[i], true
			}
		}
	}
	return nil, false
}

// Narrower returns code's topic and every topic under it.
func Narrower(code string) []*Topic {
	tx := load()
	var out []*Topic
	var walk func(string)
	walk = func(c string) {
		if t, ok := tx.byCode[c]; ok {
			out = append(out, t)
		}
		for i := range tx.Topics {
			if tx.Topics[i].Parent == c {
				walk(tx.Topics[i].Code)
			}
		}
	}
	walk(code)
	return out
}
