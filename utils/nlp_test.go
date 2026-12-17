package utils

import (
	"math"
	"slices"
	"testing"
)

func TestTokenize(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		in   string
		want []string
	}{
		{
			name: "empty and punctuation only",
			in:   "   , - _ / 123 !@# ",
			want: []string{},
		},
		{
			name: "splits delimiters and lowercases",
			in:   "Python, Machine-Learning / Docker_Kubernetes",
			want: []string{"python", "machine", "learn", "docker", "kubernetes"},
		},
		{
			name: "maps Indonesian IT terms to canonical English lemmas",
			in:   "Pengembangan keamanan jaringan dan visualisasi data",
			want: []string{"develop", "security", "network", "visualize", "data"},
		},
		{
			name: "filters English and Indonesian stopwords and 1-char tokens",
			in:   "I am a developer yang dan di dengan Go",
			want: []string{"develop", "go"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := Tokenize(tt.in)
			if !slices.Equal(got, tt.want) {
				t.Fatalf("Tokenize(%q) = %v, want %v", tt.in, got, tt.want)
			}
		})
	}
}

func TestTFIDFAndCosineSimilarity(t *testing.T) {
	t.Parallel()

	corpus := [][]string{
		Tokenize("Python machine learning data science"),
		Tokenize("Golang docker kubernetes backend microservices"),
		Tokenize("React typescript frontend tailwind"),
	}
	idf := BuildIDF(corpus)
	if len(idf) == 0 {
		t.Fatal("BuildIDF returned empty map")
	}

	qVec := L2Normalize(TFIDFVector(Tokenize("golang docker kubernetes"), idf))
	goVec := L2Normalize(TFIDFVector(corpus[1], idf))
	pyVec := L2Normalize(TFIDFVector(corpus[0], idf))

	simMatch := CosineSimilarity(qVec, goVec)
	simOther := CosineSimilarity(qVec, pyVec)
	if simMatch <= 0.5 || simMatch <= simOther {
		t.Fatalf("expected golang match (%.4f) > 0.5 and > python (%.4f)", simMatch, simOther)
	}
	if got := CosineSimilarity(qVec, map[string]float64{}); got != 0 {
		t.Fatalf("empty vector cosine = %v, want 0", got)
	}
	if self := CosineSimilarity(qVec, qVec); math.Abs(self-1.0) > 1e-9 {
		t.Fatalf("self cosine = %v, want 1.0", self)
	}
}
