package service

import (
	"fmt"
	"testing"

	"github.com/reganputra/skripsi-backend/repository"
)

type benchMentorRepo struct {
	repository.MentorRepository
	docs []repository.MentorDoc
}

func (r *benchMentorRepo) FindAllMentorDocs() ([]repository.MentorDoc, error) {
	return r.docs, nil
}

func buildBenchMentors(n int) []repository.MentorDoc {
	domains := []string{
		"Python, Machine Learning, TensorFlow, Data Science, Analytics",
		"Golang, Docker, Kubernetes, Microservices, PostgreSQL, Redis",
		"React, TypeScript, Next.js, Tailwind, Frontend Architecture",
		"Product Management, Agile, Roadmapping, User Research, SQL",
		"UI/UX Design, Figma, Prototyping, Design Systems, Usability",
	}
	docs := make([]repository.MentorDoc, n)
	for i := range docs {
		docs[i] = repository.MentorDoc{
			UserID:          uint(i + 1),
			Name:            fmt.Sprintf("Mentor %d", i+1),
			Skills:          domains[i%len(domains)],
			Interests:       "mentoring, career growth, engineering",
			CareerInterests: "software engineering, leadership",
			MentorBio:       "Experienced industry engineer helping students prepare for tech careers.",
			Position:        "Senior Engineer",
			CompanyName:     "Tech Corp",
			IndustryName:    "Technology",
			MentorQuota:     5,
		}
	}
	return docs
}

func BenchmarkRecommendMentors_500CorpusWarmCache(b *testing.B) {
	svc := NewRecommendationService(&benchMentorRepo{docs: buildBenchMentors(500)})
	// Warm the corpus cache once before timing query latency.
	if _, err := svc.RecommendMentors("golang docker kubernetes", 10); err != nil {
		b.Fatalf("warmup: %v", err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_, err := svc.RecommendMentors("golang docker kubernetes microservices backend", 10)
		if err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkRecommendMentors_500CorpusColdBuild(b *testing.B) {
	svc := NewRecommendationService(&benchMentorRepo{docs: buildBenchMentors(500)})

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		svc.InvalidateCorpus()
		_, err := svc.RecommendMentors("golang docker kubernetes microservices backend", 10)
		if err != nil {
			b.Fatal(err)
		}
	}
}
