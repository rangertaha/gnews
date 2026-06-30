// SPDX-License-Identifier: MIT

package topics

import (
	"strings"
	"testing"
)

func TestModelSeparatesTopics(t *testing.T) {
	// Two clearly distinct themes: space exploration vs. cooking.
	docs := []string{
		"rocket launch orbit astronaut space station mission",
		"orbit satellite rocket space telescope galaxy mission",
		"recipe garlic onion tomato pasta sauce kitchen",
		"baking flour sugar butter recipe oven kitchen dessert",
	}
	topics := Model(docs, "en", 2, DefaultParams())
	if len(topics) != 2 {
		t.Fatalf("got %d topics, want 2", len(topics))
	}

	// Each topic should be dominated by one theme. Check that "rocket" and
	// "recipe" do not both top the same topic.
	spaceTopic, foodTopic := -1, -1
	for i, top := range topics {
		words := strings.Join(top.Words, " ")
		if strings.Contains(words, "rocket") || strings.Contains(words, "space") {
			spaceTopic = i
		}
		if strings.Contains(words, "recipe") || strings.Contains(words, "kitchen") {
			foodTopic = i
		}
	}
	if spaceTopic == -1 || foodTopic == -1 || spaceTopic == foodTopic {
		t.Errorf("topics not separated: %+v", topics)
	}
}

func TestModelEmpty(t *testing.T) {
	if got := Model(nil, "en", 3, DefaultParams()); got != nil {
		t.Errorf("expected nil for empty corpus, got %v", got)
	}
}
