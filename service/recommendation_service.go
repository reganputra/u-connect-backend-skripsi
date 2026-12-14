package service

import (
	"context"
	"log"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/reganputra/skripsi-backend/repository"
	"github.com/reganputra/skripsi-backend/utils"
	"golang.org/x/sync/singleflight"
)

const recommendationInvalidateChannel = "uconnect:recommend:invalidate:v1"

// RecommendResult holds a mentor profile + their similarity score against the query.
type RecommendResult struct {
	UserID          uint               `json:"user_id"`
	Name            string             `json:"name"`
	ProfilePicture  string             `json:"profile_picture"`
	MentorBio       string             `json:"mentor_bio"`
	Skills          string             `json:"skills"`
	Interests       string             `json:"interests"`
	CareerInterests string             `json:"career_interests"`
	Position        string             `json:"position"`
	CompanyName     string             `json:"company_name"`
	IndustryName    string             `json:"industry_name"`
	IndustryType    string             `json:"industry_type"`
	YearsExperience int                `json:"years_experience"`
	ScoreBreakdown  map[string]float64 `json:"score_breakdown,omitempty"`
	MentorQuota     int                `json:"mentor_quota"`
	SimilarityScore float64            `json:"similarity_score"`
}

func toSet(tokens []string) map[string]struct{} {
	set := make(map[string]struct{}, len(tokens))
	for _, t := range tokens {
		if t == "" {
			continue
		}
		set[t] = struct{}{}
	}
	return set
}

// deduplicateInterests returns only the items in interests that are NOT already
// present in skills (case-insensitive, comma-separated input).
func deduplicateInterests(skills, interests string) string {
	skillSet := make(map[string]struct{})
	for _, item := range strings.Split(skills, ",") {
		norm := strings.ToLower(strings.TrimSpace(item))
		if norm != "" {
			skillSet[norm] = struct{}{}
		}
	}
	unique := make([]string, 0)
	for _, item := range strings.Split(interests, ",") {
		trimmed := strings.TrimSpace(item)
		if trimmed == "" {
			continue
		}
		if _, exists := skillSet[strings.ToLower(trimmed)]; !exists {
			unique = append(unique, trimmed)
		}
	}
	return strings.Join(unique, ", ")
}

// RecommendationService computes mentor recommendations using TF-IDF + Cosine Similarity.
type RecommendationService interface {
	RecommendMentors(studentText string, topN int) ([]RecommendResult, error)
	InvalidateCorpus()
	Close()
}

// corpusCacheSnapshot is a consistent point-in-time read of all corpus cache fields.
type corpusCacheSnapshot struct {
	docs           []repository.MentorDoc
	texts          []string
	tokenSets      []map[string]struct{}
	idf            map[string]float64
	normalizedVecs []map[string]float64
}

// corpusCache holds pre-built, pre-normalized mentor vectors.
// Invalidated after cacheTTL or explicitly via InvalidateCorpus; thread-safe via RWMutex.
type corpusCache struct {
	mu             sync.RWMutex
	docs           []repository.MentorDoc
	tokenSets      []map[string]struct{}
	texts          []string
	idf            map[string]float64   // corpus-level IDF (mentor docs only)
	normalizedVecs []map[string]float64 // L2-normalized TF-IDF vectors per mentor
	loadedAt       time.Time
	gen            uint64 // incremented on every invalidation to prevent stale singleflight write-backs
}

const cacheTTL = 5 * time.Minute

// minScore is the minimum cosine similarity threshold for mentor recommendations.
const minScore = 0.1

type recommendationService struct {
	mentorRepo repository.MentorRepository
	cache      corpusCache
	sfGroup    singleflight.Group

	redis        *redis.Client
	subscription *redis.PubSub
	cancel       context.CancelFunc
	closeOnce    sync.Once
	wg           sync.WaitGroup
}

func NewRecommendationService(mentorRepo repository.MentorRepository) RecommendationService {
	return &recommendationService{mentorRepo: mentorRepo}
}

// NewRecommendationServiceWithRedis wires cross-replica cache invalidation over
// Redis Pub/Sub (M-2). If client is nil, operates in local-only mode.
func NewRecommendationServiceWithRedis(ctx context.Context, mentorRepo repository.MentorRepository, client *redis.Client) RecommendationService {
	s := &recommendationService{
		mentorRepo: mentorRepo,
		redis:      client,
	}
	if client == nil {
		return s
	}
	sub := client.Subscribe(ctx, recommendationInvalidateChannel)
	if _, err := sub.Receive(ctx); err != nil {
		_ = sub.Close()
		log.Printf("⚠️  Recommendation cache Redis subscribe failed (local-only): %v", err)
		return s
	}
	s.subscription = sub
	workerCtx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	s.wg.Add(1)
	go s.listenInvalidations(workerCtx)
	return s
}

func (s *recommendationService) listenInvalidations(ctx context.Context) {
	defer s.wg.Done()
	ch := s.subscription.Channel()
	for {
		select {
		case <-ctx.Done():
			return
		case _, ok := <-ch:
			if !ok {
				return
			}
			s.clearLocalCaches()
		}
	}
}

func (s *recommendationService) clearLocalCaches() {
	s.cache.mu.Lock()
	s.cache.loadedAt = time.Time{}
	s.cache.gen++
	s.cache.mu.Unlock()
}

// InvalidateCorpus clears both local corpus caches immediately and broadcasts
// invalidation to sibling replicas via Redis Pub/Sub when configured (M-2).
func (s *recommendationService) InvalidateCorpus() {
	s.clearLocalCaches()
	if s.redis != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := s.redis.Publish(ctx, recommendationInvalidateChannel, "invalidate").Err(); err != nil {
			log.Printf("⚠️  Recommendation cache invalidation publish failed: %v", err)
		}
	}
}

func (s *recommendationService) Close() {
	s.closeOnce.Do(func() {
		if s.cancel != nil {
			s.cancel()
		}
		if s.subscription != nil {
			_ = s.subscription.Close()
		}
		s.wg.Wait()
	})
}

// dotProduct computes the dot product of two sparse vectors.
// When both vectors are L2-normalized, dot(a, b) == CosineSimilarity(a, b) — no sqrt needed.
func dotProduct(a, b map[string]float64) float64 {
	var sum float64
	for k, va := range a {
		sum += va * b[k]
	}
	return sum
}

func (c *corpusCache) readFresh() (corpusCacheSnapshot, uint64, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if !c.loadedAt.IsZero() && time.Since(c.loadedAt) < cacheTTL {
		return corpusCacheSnapshot{
			docs:           c.docs,
			texts:          c.texts,
			tokenSets:      c.tokenSets,
			idf:            c.idf,
			normalizedVecs: c.normalizedVecs,
		}, c.gen, true
	}
	return corpusCacheSnapshot{}, c.gen, false
}

// loadCorpusWith prevents cache thundering herds using double-checked locking
// and singleflight.Group so concurrent expired-cache hits share a single DB query (M-2).
func (s *recommendationService) loadCorpusWith(cache *corpusCache, sfKey string, tokenize func(string) []string) (corpusCacheSnapshot, error) {
	if snap, _, ok := cache.readFresh(); ok {
		return snap, nil
	}

	val, err, _ := s.sfGroup.Do(sfKey, func() (any, error) {
		// Double-check after entering singleflight in case a concurrent load just completed.
		if snap, _, ok := cache.readFresh(); ok {
			return snap, nil
		}
		_, startGen, _ := cache.readFresh()

		docs, err := s.mentorRepo.FindAllMentorDocs()
		if err != nil {
			return corpusCacheSnapshot{}, err
		}

		texts := make([]string, len(docs))
		sets := make([]map[string]struct{}, len(docs))
		corpusTokens := make([][]string, len(docs))
		for i, d := range docs {
			uniqueInterests := deduplicateInterests(d.Skills, d.Interests)
			uniqueCareerInterests := deduplicateInterests(d.Skills, d.CareerInterests)
			parts := []string{
				d.Skills, d.Skills,
				uniqueInterests, uniqueCareerInterests,
				d.MentorBio, d.Position, d.CompanyName, d.IndustryName, d.IndustryType, d.ExperienceText,
			}
			texts[i] = strings.Join(parts, " ")
			corpusTokens[i] = tokenize(texts[i])
			sets[i] = toSet(corpusTokens[i])
		}

		idf := utils.BuildIDF(corpusTokens)
		normVecs := make([]map[string]float64, len(docs))
		for i, tokens := range corpusTokens {
			normVecs[i] = utils.L2Normalize(utils.TFIDFVector(tokens, idf))
		}

		snap := corpusCacheSnapshot{
			docs:           docs,
			texts:          texts,
			tokenSets:      sets,
			idf:            idf,
			normalizedVecs: normVecs,
		}

		cache.mu.Lock()
		// Only cache if no invalidation occurred while the DB query was in flight.
		if cache.gen == startGen {
			cache.docs = docs
			cache.texts = texts
			cache.tokenSets = sets
			cache.idf = idf
			cache.normalizedVecs = normVecs
			cache.loadedAt = time.Now()
		}
		cache.mu.Unlock()

		return snap, nil
	})
	if err != nil {
		return corpusCacheSnapshot{}, err
	}
	return val.(corpusCacheSnapshot), nil
}

func (s *recommendationService) loadCorpus() (corpusCacheSnapshot, error) {
	return s.loadCorpusWith(&s.cache, "corpus_lemma", utils.Tokenize)
}

func (s *recommendationService) RecommendMentors(studentText string, topN int) ([]RecommendResult, error) {
	return s.recommend(studentText, topN, s.loadCorpus, utils.Tokenize)
}

func (s *recommendationService) recommend(studentText string, topN int, load func() (corpusCacheSnapshot, error), tokenize func(string) []string) ([]RecommendResult, error) {
	cleanedQuery := strings.TrimSpace(studentText)

	snap, err := load()
	if err != nil {
		return nil, err
	}
	if len(snap.docs) == 0 {
		return []RecommendResult{}, nil
	}

	studentTokens := tokenize(cleanedQuery)
	studentVec := utils.L2Normalize(utils.TFIDFVector(studentTokens, snap.idf))

	results := make([]RecommendResult, len(snap.docs))
	for i, doc := range snap.docs {
		textScore := dotProduct(studentVec, snap.normalizedVecs[i])

		results[i] = RecommendResult{
			UserID:          doc.UserID,
			Name:            doc.Name,
			ProfilePicture:  doc.ProfilePicture,
			MentorBio:       doc.MentorBio,
			Skills:          doc.Skills,
			Interests:       doc.Interests,
			CareerInterests: doc.CareerInterests,
			Position:        doc.Position,
			CompanyName:     doc.CompanyName,
			IndustryName:    doc.IndustryName,
			IndustryType:    doc.IndustryType,
			YearsExperience: doc.YearsExperience,
			ScoreBreakdown: map[string]float64{
				"text_similarity": textScore,
			},
			MentorQuota:     doc.MentorQuota,
			SimilarityScore: textScore,
		}
	}

	filtered := results[:0]
	for _, r := range results {
		if r.SimilarityScore >= minScore {
			filtered = append(filtered, r)
		}
	}
	results = filtered

	sort.Slice(results, func(i, j int) bool {
		return results[i].SimilarityScore > results[j].SimilarityScore
	})

	if topN > 0 && topN < len(results) {
		results = results[:topN]
	}

	return results, nil
}
