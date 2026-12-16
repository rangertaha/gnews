// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/rangertaha/newspaper/client"
)

// Training tools: an agent labels the pages a server kept, and the server
// retrains its body model from the labels.

type trainingStatusOut struct {
	Server            string  `json:"server"`
	Labeled           int64   `json:"labeled"`
	Unlabeled         int64   `json:"unlabeled" jsonschema:"pages waiting for a label"`
	BodyModel         string  `json:"body_model" jsonschema:"shipped, or trained by the server from labels"`
	BodyModelTime     string  `json:"body_model_time,omitempty"`
	BodyModelPages    int64   `json:"body_model_pages,omitempty" jsonschema:"labelled pages the trained model learned from"`
	BodyModelF1       float64 `json:"body_model_f1,omitempty" jsonschema:"the trained model's text F1 on held-out labelled pages"`
	ShippedModelF1    float64 `json:"shipped_model_f1,omitempty" jsonschema:"the shipped model's text F1 on the same pages"`
	LinkModelExamples int64   `json:"link_model_examples" jsonschema:"fetches the link model has learned from"`
}

type listTrainingIn struct {
	Server  string `json:"server,omitempty" jsonschema:"a server's name from list_servers; default: the default server"`
	Labeled bool   `json:"labeled,omitempty" jsonschema:"list labelled pages instead of those waiting"`
	Limit   int    `json:"limit,omitempty" jsonschema:"maximum pages (default 20)"`
}

type trainingPageOut struct {
	ID         uint64 `json:"id"`
	URL        string `json:"url"`
	Language   string `json:"language,omitempty"`
	Reason     string `json:"reason" jsonschema:"sample (a fetched page) or not_article (one the extractor rejected)"`
	Labeled    bool   `json:"labeled"`
	NotArticle bool   `json:"not_article,omitempty"`
	LabeledBy  string `json:"labeled_by,omitempty"`
	Created    string `json:"created"`
}

type listTrainingOut struct {
	Server string            `json:"server"`
	Pages  []trainingPageOut `json:"pages"`
}

type getTrainingIn struct {
	Server string `json:"server,omitempty" jsonschema:"a server's name from list_servers; default: the default server"`
	ID     uint64 `json:"id" jsonschema:"the page's id from list_training_pages"`
}

type blockOut struct {
	Index     int     `json:"index"`
	Tag       string  `json:"tag"`
	Text      string  `json:"text" jsonschema:"the block's text, cut at 400 characters"`
	Score     float64 `json:"score" jsonschema:"the body model's chance that it is article text"`
	Extracted bool    `json:"extracted" jsonschema:"in the text the extractor gives now"`
	Labeled   bool    `json:"labeled,omitempty" jsonschema:"in the page's label"`
}

type getTrainingOut struct {
	Server string          `json:"server"`
	Page   trainingPageOut `json:"page"`
	Blocks []blockOut      `json:"blocks"`
}

type labelIn struct {
	Server     string `json:"server,omitempty" jsonschema:"a server's name from list_servers; default: the default server"`
	ID         uint64 `json:"id" jsonschema:"the page's id"`
	Blocks     []int  `json:"blocks,omitempty" jsonschema:"indexes of the blocks that are the article's own text: headline-free body paragraphs, subheadings and quotes inside it; not menus, bylines, captions, related links, ads, comments or footers"`
	NotArticle bool   `json:"not_article,omitempty" jsonschema:"the page has no article: a section front, list, video, gallery or error page"`
	LabeledBy  string `json:"labeled_by,omitempty" jsonschema:"who labels it (default: mcp)"`
}

type labelOut struct {
	Server string          `json:"server"`
	Page   trainingPageOut `json:"page"`
}

type trainOut struct {
	Server    string  `json:"server"`
	Labeled   int     `json:"labeled"`
	Train     int     `json:"train" jsonschema:"labelled pages trained on"`
	Holdout   int     `json:"holdout" jsonschema:"labelled pages held out to judge the new model"`
	F1        float64 `json:"f1" jsonschema:"the new model's text F1 on the held-out pages"`
	ShippedF1 float64 `json:"shipped_f1"`
	CurrentF1 float64 `json:"current_f1"`
	Accepted  bool    `json:"accepted" jsonschema:"the new model is now in use"`
	Reason    string  `json:"reason"`
}

func fromTrainingPage(p client.TrainingPage) trainingPageOut {
	return trainingPageOut{ID: p.ID, URL: p.URL, Language: p.Language, Reason: p.Reason, Labeled: p.Labeled,
		NotArticle: p.NotArticle, LabeledBy: p.LabeledBy, Created: p.Created.UTC().Format(time.RFC3339)}
}

func (t *mcpTools) addTrainingTools(srv *mcp.Server, serverSchema func(map[string]*jsonschema.Schema)) {
	mcp.AddTool(srv, &mcp.Tool{
		Name:  "training_status",
		Title: "Training data and models",
		Description: "A server's training data and models: pages labelled and waiting, whether its body model " +
			"(which finds article text) is the shipped one or one it trained from labels, with both models' F1 " +
			"on held-out labelled pages, and how many fetches its link model has learned from.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: ptr(false)},
		InputSchema: schemaFor[serverIn](serverSchema),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in serverIn) (*mcp.CallToolResult, trainingStatusOut, error) {
		c, name, err := t.server(in.Server)
		if err != nil {
			return nil, trainingStatusOut{}, err
		}
		st, err := c.TrainingStatus(ctx)
		if err != nil {
			return nil, trainingStatusOut{}, err
		}
		out := trainingStatusOut{Server: name, Labeled: st.Labeled, Unlabeled: st.Unlabeled, BodyModel: st.BodyModel,
			BodyModelPages: st.BodyModelPages, BodyModelF1: st.BodyModelF1, ShippedModelF1: st.ShippedModelF1,
			LinkModelExamples: st.LinkModelExamples}
		if !st.BodyModelTime.IsZero() {
			out.BodyModelTime = st.BodyModelTime.UTC().Format(time.RFC3339)
		}
		return nil, out, nil
	})
	mcp.AddTool(srv, &mcp.Tool{
		Name:  "list_training_pages",
		Title: "List pages to label",
		Description: "List the pages a server kept from its crawls for labelling (or, with labeled, those already " +
			"labelled). Label one with get_training_page, then label_training_page.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: ptr(false)},
		InputSchema: schemaFor[listTrainingIn](serverSchema),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in listTrainingIn) (*mcp.CallToolResult, listTrainingOut, error) {
		c, name, err := t.server(in.Server)
		if err != nil {
			return nil, listTrainingOut{}, err
		}
		limit := in.Limit
		if limit <= 0 {
			limit = 20
		}
		pages, err := c.TrainingPages(ctx, in.Labeled, limit)
		if err != nil {
			return nil, listTrainingOut{}, err
		}
		out := listTrainingOut{Server: name, Pages: []trainingPageOut{}}
		for _, p := range pages {
			out.Pages = append(out.Pages, fromTrainingPage(p))
		}
		return nil, out, nil
	})
	mcp.AddTool(srv, &mcp.Tool{
		Name:  "get_training_page",
		Title: "Show a page's text blocks",
		Description: "Show a kept page as the body model sees it: its text blocks in order, each with the model's " +
			"score and whether the extractor keeps it now. Decide which blocks are the article's own text and " +
			"send their indexes to label_training_page.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: ptr(false)},
		InputSchema: schemaFor[getTrainingIn](serverSchema),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in getTrainingIn) (*mcp.CallToolResult, getTrainingOut, error) {
		c, name, err := t.server(in.Server)
		if err != nil {
			return nil, getTrainingOut{}, err
		}
		p, blocks, err := c.TrainingPage(ctx, in.ID)
		if err != nil {
			return nil, getTrainingOut{}, err
		}
		out := getTrainingOut{Server: name, Page: fromTrainingPage(*p), Blocks: []blockOut{}}
		for _, b := range blocks {
			text := b.Text
			if r := []rune(text); len(r) > 400 {
				text = string(r[:400]) + "…"
			}
			out.Blocks = append(out.Blocks, blockOut{Index: b.Index, Tag: b.Tag, Text: text, Score: b.Score,
				Extracted: b.Extracted, Labeled: b.Labeled})
		}
		return nil, out, nil
	})
	mcp.AddTool(srv, &mcp.Tool{
		Name:  "train_body_model",
		Title: "Retrain the body model",
		Description: "Retrain a server's body model from its labelled pages now (it also does so after runs that bring " +
			"20 new labels, and daily). It holds out the pages of one site in five and uses the new model only if it scores at " +
			"least as well there as the shipped and the current model. Needs at least 10 labelled pages.",
		Annotations: &mcp.ToolAnnotations{IdempotentHint: true, DestructiveHint: ptr(false), OpenWorldHint: ptr(false)},
		InputSchema: schemaFor[serverIn](serverSchema),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in serverIn) (*mcp.CallToolResult, trainOut, error) {
		c, name, err := t.server(in.Server)
		if err != nil {
			return nil, trainOut{}, err
		}
		r, err := c.TrainBodyModel(ctx)
		if err != nil {
			return nil, trainOut{}, err
		}
		return nil, trainOut{Server: name, Labeled: r.Labeled, Train: r.Train, Holdout: r.Holdout, F1: r.F1,
			ShippedF1: r.ShippedF1, CurrentF1: r.CurrentF1, Accepted: r.Accepted, Reason: r.Reason}, nil
	})
	mcp.AddTool(srv, &mcp.Tool{
		Name:  "label_training_page",
		Title: "Label a page",
		Description: "Label a kept page: give the indexes of the blocks that are the article's own text, or " +
			"not_article for a page with no article. Labels train the server's body model. Relabelling replaces " +
			"the label.",
		Annotations: &mcp.ToolAnnotations{IdempotentHint: true, DestructiveHint: ptr(false), OpenWorldHint: ptr(false)},
		InputSchema: schemaFor[labelIn](serverSchema),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in labelIn) (*mcp.CallToolResult, labelOut, error) {
		c, name, err := t.server(in.Server)
		if err != nil {
			return nil, labelOut{}, err
		}
		by := in.LabeledBy
		if by == "" {
			by = "mcp"
		}
		p, err := c.LabelPage(ctx, in.ID, in.Blocks, in.NotArticle, by)
		if err != nil {
			return nil, labelOut{}, err
		}
		return nil, labelOut{Server: name, Page: fromTrainingPage(*p)}, nil
	})
}
