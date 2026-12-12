package index

import (
	"context"
	"math"
	"path/filepath"
	"testing"
	"time"
)

func TestSearchRanksOnlyUsableEmbeddings(t *testing.T) {
	ctx := t.Context()
	s, err := NewStore(filepath.Join(t.TempDir(), "index.db"))
	if err != nil {
		t.Fatal(err)
	}
	mustCloseStore(t, s)
	if _, err := s.EnsureEmbeddingMetadata(ctx, EmbeddingMetadata{Model: "test", Dimensions: 2, Normalized: true}); err != nil {
		t.Fatal(err)
	}
	for path, data := range map[string][]byte{
		"empty":     {},
		"truncated": {1, 2, 3},
		"nan":       EncodeFloat32([]float32{float32(math.NaN()), 0}),
		"badscale":  append(EncodeFloat32([]float32{0, -1}), 0, 1),
		"valid":     EncodeInt8([]float32{0, 1}), // zero similarity is valid
	} {
		doc := &Document{Path: "docs/" + path, Hash: path, ModifiedAt: time.Now()}
		if err := s.ReindexDocument(ctx, doc, []ChunkRecord{{Content: "apricot", Embedding: data}}); err != nil {
			t.Fatal(err)
		}
	}
	query := []float32{1, 0}
	keywords := make(map[int]*searchCandidate)
	if _, err := s.collectFTSCandidatesFiltered(ctx, "apricot", query, 10, "docs/", 0, keywords, "", nil); err != nil {
		t.Fatal(err)
	}
	if len(keywords) != 5 {
		t.Fatalf("keyword matches = %d, want 5", len(keywords))
	}
	for _, c := range keywords {
		if c.hasVector != (c.result.DocumentPath == "docs/valid") {
			t.Errorf("unexpected vector signal for %s: %v", c.result.DocumentPath, c.hasVector)
		}
	}
	for _, graph := range []bool{false, true} {
		if graph {
			if err := s.BuildHNSW(ctx); err != nil {
				t.Fatal(err)
			}
			if s.HNSWLen() != 1 {
				t.Fatalf("HNSW contains %d nodes, want only the usable embedding", s.HNSWLen())
			}
		}
		hits, err := s.Search(ctx, "orchestra", query, 10, "docs/")
		if err != nil || len(hits) != 1 || hits[0].DocumentPath != "docs/valid" {
			t.Fatalf("graph=%v: semantic results=%+v, err=%v", graph, hits, err)
		}
		similar, err := s.FindSimilar(ctx, hits[0].ChunkID, 10)
		if err != nil || len(similar) != 0 {
			t.Fatalf("graph=%v: invalid neighbors=%+v, err=%v", graph, similar, err)
		}
	}
}

func TestThresholdBeforeDiversity(t *testing.T) {
	in := []SearchResult{
		{ChunkID: 1, DocumentPath: "A", ChunkIndex: 0, Score: .9},
		{ChunkID: 2, DocumentPath: "A", ChunkIndex: 1, Score: .8},
		{ChunkID: 3, DocumentPath: "B", ChunkIndex: 0, Score: .2},
	}
	out := finalizeSearchResults(in, .5, 2)
	if len(out) != 2 || out[0].ChunkID != 1 || out[1].ChunkID != 2 {
		t.Fatalf("eligible A chunks lost: %+v", out)
	}
}

func TestSemanticCandidateBudgetIndependentOfOutput(t *testing.T) {
	s, err := NewStore(filepath.Join(t.TempDir(), "quant.db"))
	if err != nil {
		t.Fatal(err)
	}
	mustCloseStore(t, s)
	seedSimilarChunks(t, s)
	s.SetReranker(NewCrossEncoderReranker(CrossEncoderConfig{ScoreWeight: 1, Completer: &stubCompleter{response: "[0.1,0.2,0.9]"}}))
	for _, graph := range []bool{false, true} {
		if graph {
			if err := s.BuildHNSW(context.Background()); err != nil {
				t.Fatal(err)
			}
		}
		ctx, diag := WithRetrievalDiagnostics(context.Background())
		out, err := s.Search(ctx, "", []float32{1, 0}, 1, "sim/")
		if err != nil || len(out) != 1 || diag.Semantic != "complete" {
			t.Fatalf("out=%v diag=%+v err=%v", out, diag, err)
		}
		if out[0].ScoreKind != "rerank_blend" || out[0].DocumentPath != "sim/far.txt" {
			t.Fatalf("limit=1 discarded semantic candidates before rerank: %+v", out)
		}
		candidates, err := s.collectVectorCandidates(ctx, []float32{1, 0}, 100, "sim/", nil, nil, "", nil)
		if err != nil || len(candidates) != 3 {
			t.Fatalf("semantic pool=%d err=%v", len(candidates), err)
		}
	}
}
