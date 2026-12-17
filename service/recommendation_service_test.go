package service

import (
	"testing"

	"github.com/reganputra/skripsi-backend/repository"
)

func TestRecommendationService_RecommendMentors(t *testing.T) {
	t.Parallel()

	t.Run("empty corpus returns empty slice", func(t *testing.T) {
		t.Parallel()
		svc := NewRecommendationService(&benchMentorRepo{docs: nil})
		got, err := svc.RecommendMentors("golang docker", 5)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(got) != 0 {
			t.Fatalf("got %d results, want 0", len(got))
		}
	})

	t.Run("ranks matching domain first, filters below minScore, and caps topN", func(t *testing.T) {
		t.Parallel()
		docs := []repository.MentorDoc{
			{UserID: 1, Name: "Frontend", Skills: "React, TypeScript, CSS, Figma"},
			{UserID: 2, Name: "Go Expert", Skills: "Golang, Docker, Kubernetes, PostgreSQL, Redis"},
			{UserID: 3, Name: "Cloud Ops", Skills: "Docker, Kubernetes, Terraform"},
			{UserID: 4, Name: "Finance", Skills: "Accounting, Audit, Tax"},
		}
		svc := NewRecommendationService(&benchMentorRepo{docs: docs})

		got, err := svc.RecommendMentors("golang docker kubernetes redis", 1)
		if err != nil {
			t.Fatalf("RecommendMentors: %v", err)
		}
		if len(got) != 1 {
			t.Fatalf("len=%d, want 1 (topN cap)", len(got))
		}
		if got[0].UserID != 2 {
			t.Fatalf("top mentor UserID=%d (%s), want 2 (Go Expert)", got[0].UserID, got[0].Name)
		}
		if got[0].SimilarityScore < minScore {
			t.Fatalf("score=%.4f < minScore %.2f", got[0].SimilarityScore, minScore)
		}
		if got[0].ScoreBreakdown["text_similarity"] != got[0].SimilarityScore {
			t.Fatalf("score_breakdown mismatch: %+v", got[0].ScoreBreakdown)
		}

		// Unrelated query should return 0 mentors above minScore.
		unrelated, err := svc.RecommendMentors("biotechnology genetics chemistry", 10)
		if err != nil {
			t.Fatalf("unrelated query: %v", err)
		}
		if len(unrelated) != 0 {
			t.Fatalf("expected 0 results for unrelated query, got %d", len(unrelated))
		}
	})
}
