// SPDX-License-Identifier: MIT

// Package learn holds the trained models: the service's link model, which
// learns from its own crawls, and the extractor's body model, trained
// offline from labelled pages.
package learn

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/fnv"
	"math"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/rangertaha/newspaper/internal/urls"
)

// dim is the number of hashed feature weights.
const dim = 1 << 18

// Model is a logistic regression over hashed features, trained online with
// AdaGrad. The service's LinkModel and the extractor's body model are
// Models.
type Model struct {
	mu   sync.Mutex
	w    []float32
	g    []float32 // AdaGrad's sum of squared gradients
	bias float64
	gb   float64
	n    int64 // examples learned
}

// LinkModel predicts whether fetching a link will give a wanted article,
// from LinkFeatures, learned from every fetch's outcome.
type LinkModel = Model

// NewModel returns an untrained model, which scores everything 0.5.
func NewModel() *Model {
	return &Model{w: make([]float32, dim), g: make([]float32, dim)}
}

// NewLinkModel returns an untrained link model.
func NewLinkModel() *LinkModel { return NewModel() }

const (
	rate = 0.2
	l2   = 1e-6
)

// Examples returns how many outcomes the model has learned from.
func (m *Model) Examples() int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.n
}

// Features are a link's hashed features.
type Features []uint32

// LinkFeatures returns the features of a link found on a site, with the
// date its feed or URL gave it (zero if none), as of now.
func LinkFeatures(rawURL string, listed, now time.Time) Features {
	return Hash(linkFeatureNames(rawURL, listed, now, true))
}

// GeneralLinkFeatures are LinkFeatures without the ones naming the site
// (host, host with first segment, host with age): what holds on any site,
// so a model learned from them can ship in the binary without knowing
// the sites it was trained on.
func GeneralLinkFeatures(rawURL string, listed, now time.Time) Features {
	return Hash(linkFeatureNames(rawURL, listed, now, false))
}

func linkFeatureNames(rawURL string, listed, now time.Time, site bool) []string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil
	}
	host := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	segs := strings.FieldsFunc(strings.ToLower(u.Path), func(r rune) bool { return r == '/' })
	var f []string
	if site {
		f = append(f, "host:"+host)
	}
	f = append(f, "depth:"+strconv.Itoa(min(len(segs), 8)))
	if len(segs) > 0 {
		f = append(f, "seg0:"+segs[0])
		if site {
			f = append(f, "host+seg0:"+host+"/"+segs[0])
		}
	}
	if len(segs) > 1 {
		f = append(f, "seg1:"+segs[1])
	}
	last := ""
	if len(segs) > 0 {
		last = segs[len(segs)-1]
	}
	if i := strings.LastIndexByte(last, '.'); i >= 0 {
		f = append(f, "ext:"+last[i+1:])
	}
	words := 0
	for _, s := range segs {
		for _, t := range strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
			switch {
			case isNumber(t) && len(t) >= 6:
				f = append(f, "longid")
			case isNumber(t):
			case len([]rune(t)) >= 3 && words < 24:
				words++
				f = append(f, "w:"+t)
			}
		}
	}
	f = append(f, "words:"+strconv.Itoa(min(words, 12)/3))
	if u.RawQuery != "" {
		f = append(f, "query")
	}
	f = append(f, "age:"+ageBucket(listed, now))
	if site {
		f = append(f, "host+age:"+host+"/"+ageBucket(listed, now))
	}
	if urls.Date(rawURL).IsZero() {
		f = append(f, "urldate:no")
	}
	return f
}

// Hash turns named features into hashed ones.
func Hash(names []string) Features {
	out := make(Features, len(names))
	for i, s := range names {
		h := fnv.New32a()
		_, _ = h.Write([]byte(s))
		out[i] = h.Sum32() % dim
	}
	return out
}

func isNumber(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
}

func ageBucket(t, now time.Time) string {
	if t.IsZero() {
		return "none"
	}
	switch d := now.Sub(t); {
	case d < 24*time.Hour:
		return "0d"
	case d < 48*time.Hour:
		return "1d"
	case d < 4*24*time.Hour:
		return "3d"
	case d < 8*24*time.Hour:
		return "7d"
	case d < 31*24*time.Hour:
		return "30d"
	}
	return "old"
}

// Score returns the probability that the link gives a wanted article.
func (m *Model) Score(f Features) float64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return sigmoid(m.dot(f))
}

func (m *Model) dot(f Features) float64 {
	z := m.bias
	for _, i := range f {
		z += float64(m.w[i])
	}
	return z
}

func sigmoid(z float64) float64 { return 1 / (1 + math.Exp(-z)) }

// Learn updates the model with one outcome: label 1 for a wanted article,
// 0 for anything else. It returns the prediction made before the update.
func (m *Model) Learn(f Features, label float64) float64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := sigmoid(m.dot(f))
	grad := p - label
	m.gb += grad * grad
	m.bias -= rate * grad / math.Sqrt(m.gb+1e-8)
	for _, i := range f {
		g := grad + l2*float64(m.w[i])
		m.g[i] += float32(g * g)
		m.w[i] -= float32(rate * g / math.Sqrt(float64(m.g[i])+1e-8))
	}
	m.n++
	return p
}

// MarshalBinary encodes the model's non-zero weights.
func (m *Model) MarshalBinary() ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var b bytes.Buffer
	b.WriteString("NPL1")
	_ = binary.Write(&b, binary.LittleEndian, m.n)
	_ = binary.Write(&b, binary.LittleEndian, m.bias)
	_ = binary.Write(&b, binary.LittleEndian, m.gb)
	for i := range m.w {
		if m.w[i] != 0 || m.g[i] != 0 {
			_ = binary.Write(&b, binary.LittleEndian, uint32(i))
			_ = binary.Write(&b, binary.LittleEndian, m.w[i])
			_ = binary.Write(&b, binary.LittleEndian, m.g[i])
		}
	}
	return b.Bytes(), nil
}

// UnmarshalBinary decodes what MarshalBinary encoded.
func (m *Model) UnmarshalBinary(data []byte) error {
	if !bytes.HasPrefix(data, []byte("NPL1")) {
		return errors.New("learn: not a link model")
	}
	r := bytes.NewReader(data[4:])
	fresh := NewModel()
	if err := errors.Join(binary.Read(r, binary.LittleEndian, &fresh.n),
		binary.Read(r, binary.LittleEndian, &fresh.bias),
		binary.Read(r, binary.LittleEndian, &fresh.gb)); err != nil {
		return err
	}
	for r.Len() > 0 {
		var i uint32
		var w, g float32
		if err := errors.Join(binary.Read(r, binary.LittleEndian, &i), binary.Read(r, binary.LittleEndian, &w),
			binary.Read(r, binary.LittleEndian, &g)); err != nil {
			return err
		}
		if i >= dim {
			return errors.New("learn: weight out of range")
		}
		fresh.w[i], fresh.g[i] = w, g
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.w, m.g, m.bias, m.gb, m.n = fresh.w, fresh.g, fresh.bias, fresh.gb, fresh.n
	return nil
}

// Clone returns an independent copy of the model, to train further.
func (m *Model) Clone() *Model {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := &Model{w: make([]float32, dim), g: make([]float32, dim), bias: m.bias, gb: m.gb, n: m.n}
	copy(c.w, m.w)
	copy(c.g, m.g)
	return c
}
