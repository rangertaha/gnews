// SPDX-License-Identifier: MIT

package client

import (
	"context"
	"time"

	pb "github.com/rangertaha/newspaper/api/newspaper/v1"
)

// TrainingStatus is a server's training data and models.
type TrainingStatus struct {
	Labeled, Unlabeled int64
	BodyModel          string // "shipped" or "trained"
	BodyModelTime      time.Time
	BodyModelPages     int64   // labelled pages the trained model learned from
	BodyModelF1        float64 // its text F1 on held-out labelled pages
	ShippedModelF1     float64 // the shipped model's on the same pages
	LinkModelExamples  int64
}

// TrainingPage is a page a server kept for labelling.
type TrainingPage struct {
	ID         uint64
	URL        string
	Language   string
	Reason     string // sample or not_article
	Labeled    bool
	NotArticle bool
	LabeledBy  string
	Created    time.Time
}

// TextBlock is one block of a kept page, as the body model sees it.
type TextBlock struct {
	Index     int
	Tag       string
	Text      string
	Score     float64 // the body model's chance it is article text
	Extracted bool    // in the text the extractor gives now
	Labeled   bool    // in the page's label
}

func fromTrainingPage(p *pb.TrainingPage) TrainingPage {
	return TrainingPage{ID: p.GetId(), URL: p.GetUrl(), Language: p.GetLanguage(), Reason: p.GetReason(),
		Labeled: p.GetLabeled(), NotArticle: p.GetNotArticle(), LabeledBy: p.GetLabeledBy(), Created: toTime(p.GetCreateTime())}
}

// TrainingStatus returns the server's training data and model state.
func (c *Client) TrainingStatus(ctx context.Context) (*TrainingStatus, error) {
	r, err := c.rpc.GetTrainingStatus(ctx, &pb.GetTrainingStatusRequest{})
	if err != nil {
		return nil, convert(err)
	}
	return &TrainingStatus{Labeled: r.GetLabeled(), Unlabeled: r.GetUnlabeled(), BodyModel: r.GetBodyModel(),
		BodyModelTime: toTime(r.GetBodyModelTime()), BodyModelPages: r.GetBodyModelPages(), BodyModelF1: r.GetBodyModelF1(),
		ShippedModelF1: r.GetShippedModelF1(), LinkModelExamples: r.GetLinkModelExamples()}, nil
}

// TrainingPages lists the kept pages, labelled or unlabelled, oldest first.
func (c *Client) TrainingPages(ctx context.Context, labeled bool, limit int) ([]TrainingPage, error) {
	r, err := c.rpc.ListTrainingPages(ctx, &pb.ListTrainingPagesRequest{Labeled: labeled, PageSize: int32(min(max(limit, 0), 500))})
	if err != nil {
		return nil, convert(err)
	}
	out := make([]TrainingPage, len(r.GetPages()))
	for i, p := range r.GetPages() {
		out[i] = fromTrainingPage(p)
	}
	return out, nil
}

// TrainingPage returns a kept page and its blocks.
func (c *Client) TrainingPage(ctx context.Context, id uint64) (*TrainingPage, []TextBlock, error) {
	r, err := c.rpc.GetTrainingPage(ctx, &pb.GetTrainingPageRequest{Id: id})
	if err != nil {
		return nil, nil, convert(err)
	}
	p := fromTrainingPage(r.GetPage())
	blocks := make([]TextBlock, len(r.GetBlocks()))
	for i, b := range r.GetBlocks() {
		blocks[i] = TextBlock{Index: int(b.GetIndex()), Tag: b.GetTag(), Text: b.GetText(), Score: b.GetScore(),
			Extracted: b.GetExtracted(), Labeled: b.GetLabeled()}
	}
	return &p, blocks, nil
}

// LabelPage labels a kept page: the blocks at these indexes are its article
// text, or, with notArticle, it has none.
func (c *Client) LabelPage(ctx context.Context, id uint64, blocks []int, notArticle bool, by string) (*TrainingPage, error) {
	idx := make([]int32, len(blocks))
	for i, b := range blocks {
		idx[i] = int32(min(max(b, -1), 1<<30))
	}
	r, err := c.rpc.LabelTrainingPage(ctx, &pb.LabelTrainingPageRequest{Id: id, Blocks: idx, NotArticle: notArticle, LabeledBy: by})
	if err != nil {
		return nil, convert(err)
	}
	p := fromTrainingPage(r.GetPage())
	return &p, nil
}

// TrainResult is what a retraining of the body model did.
type TrainResult struct {
	Labeled, Train, Holdout  int
	F1, ShippedF1, CurrentF1 float64 // text F1 on the held-out pages
	Accepted                 bool    // the new model is now in use
	Reason                   string
}

// TrainBodyModel retrains the server's body model from its labelled pages
// now.
func (c *Client) TrainBodyModel(ctx context.Context) (*TrainResult, error) {
	r, err := c.rpc.TrainBodyModel(ctx, &pb.TrainBodyModelRequest{})
	if err != nil {
		return nil, convert(err)
	}
	return &TrainResult{Labeled: int(r.GetLabeled()), Train: int(r.GetTrain()), Holdout: int(r.GetHoldout()),
		F1: r.GetF1(), ShippedF1: r.GetShippedF1(), CurrentF1: r.GetCurrentF1(), Accepted: r.GetAccepted(),
		Reason: r.GetReason()}, nil
}
