package utils

import "testing"

const sampleProfileText = "Python, Go, Machine-Learning, Data Analytics, Docker/Kubernetes, " +
	"Pengembangan backend microservices, visualisasi data, dan arsitektur sistem terdistribusi."

func BenchmarkTokenize(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		_ = Tokenize(sampleProfileText)
	}
}

func BenchmarkTFIDFAndL2Normalize(b *testing.B) {
	corpus := make([][]string, 500)
	for i := range corpus {
		corpus[i] = Tokenize(sampleProfileText)
	}
	idf := BuildIDF(corpus)
	queryTokens := Tokenize("Python machine learning backend docker kubernetes")

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_ = L2Normalize(TFIDFVector(queryTokens, idf))
	}
}
