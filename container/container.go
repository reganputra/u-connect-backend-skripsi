package container

import (
	"context"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/reganputra/skripsi-backend/controllers"
	"github.com/reganputra/skripsi-backend/middleware"
	"github.com/reganputra/skripsi-backend/repository"
	"github.com/reganputra/skripsi-backend/service"
	"github.com/reganputra/skripsi-backend/ws"
	"gorm.io/gorm"
)

type AppContainer struct {
	// Only exposing the repositories/services we need directly outside
	UserRepo        repository.UserRepository
	AnalyticsRepo   repository.AnalyticsRepository
	PageViewBatcher *middleware.PageViewBatcher
	NotifSvc        service.NotificationService
	AnnouncementSvc service.AnnouncementService
	MessageSvc      service.MessageService
	RecommendSvc    service.RecommendationService

	// All Controllers
	AuthCtrl         *controllers.AuthController
	ProfileCtrl      *controllers.ProfileController
	DirectoryCtrl    *controllers.DirectoryController
	CompanyCtrl      *controllers.CompanyController
	PortfolioCtrl    *controllers.PortfolioController
	FeedCtrl         *controllers.FeedController
	GroupCtrl        *controllers.GroupController
	EventCtrl        *controllers.EventController
	JobCtrl          *controllers.JobController
	ReportCtrl       *controllers.ReportController
	AdminCtrl        *controllers.AdminController
	MentorCtrl       *controllers.MentorController
	FollowCtrl       *controllers.FollowController
	MessageCtrl      *controllers.MessageController
	NotifCtrl        *controllers.NotificationController
	ActivityCtrl     *controllers.ActivityController
	AnalyticsCtrl    *controllers.AnalyticsController
	EvalCtrl         *controllers.EvaluationController
	AnnouncementCtrl *controllers.AnnouncementController
}

// Build wires up all dependencies without Redis-backed caches/throttlers.
func Build(db *gorm.DB, hub *ws.Hub) *AppContainer {
	return BuildWithRedis(db, hub, nil)
}

// BuildWithRedis wires up all dependencies including Redis-backed notification
// throttling (M-4), cross-replica recommendation cache invalidation (M-2), and
// batched PageView writes (M-4).
func BuildWithRedis(db *gorm.DB, hub *ws.Hub, redisClient *redis.Client) *AppContainer {
	// ── Repositories ──────────────────────────────────────────────────────────
	userRepo := repository.NewUserRepository(db)
	profileRepo := repository.NewProfileRepository(db)
	companyRepo := repository.NewCompanyRepository(db)
	portfolioRepo := repository.NewPortfolioRepository(db)
	postRepo := repository.NewPostRepository(db)
	commentRepo := repository.NewCommentRepository(db)
	reactionRepo := repository.NewReactionRepository(db)
	voteRepo := repository.NewVoteRepository(db)
	groupRepo := repository.NewGroupRepository(db)
	memberRepo := repository.NewGroupMemberRepository(db)
	articleRepo := repository.NewGroupArticleRepository(db)
	gCommentRepo := repository.NewGroupCommentRepository(db)
	gReactionRepo := repository.NewGroupReactionRepository(db)
	eventRepo := repository.NewEventRepository(db)
	agendaRepo := repository.NewEventAgendaRepository(db)
	regRepo := repository.NewEventRegistrationRepository(db)
	jobRepo := repository.NewJobRepository(db)
	jobAppRepo := repository.NewJobApplicationRepository(db)
	reportRepo := repository.NewReportRepository(db)
	adminRepo := repository.NewAdminRepository(db)
	categoryRepo := repository.NewCategoryRepository(db)
	logRepo := repository.NewAdminActivityLogRepository(db)
	announcementRepo := repository.NewAnnouncementRepository(db)
	mentorRepo := repository.NewMentorRepository(db)
	mentorRequestRepo := repository.NewMentorRequestRepository(db)
	mentoringSessionRepo := repository.NewMentoringSessionRepository(db)
	followRepo := repository.NewFollowRepository(db)
	messageRepo := repository.NewMessageRepository(db)
	notifRepo := repository.NewNotificationRepository(db)
	analyticsRepo := repository.NewAnalyticsRepository(db)

	// C-1: backfill now runs inside RunMigrations (before Listen); no-op here.

	// ── Services ──────────────────────────────────────────────────────────────
	notifSvc := service.NewNotificationService(notifRepo, hub)
	if redisClient != nil {
		notifSvc.SetThrottler(service.NewRedisNotificationThrottler(redisClient))
	}
	authSvc := service.NewAuthService(userRepo, profileRepo)
	profileSvc := service.NewProfileService(profileRepo, userRepo)
	companySvc := service.NewCompanyService(companyRepo, userRepo, profileRepo)
	portfolioSvc := service.NewPortfolioService(portfolioRepo)
	feedSvc := service.NewFeedService(postRepo, commentRepo, reactionRepo, voteRepo, userRepo, notifSvc)
	groupSvc := service.NewGroupService(groupRepo, memberRepo, articleRepo, gCommentRepo, gReactionRepo, userRepo, notifSvc)
	eventSvc := service.NewEventService(eventRepo, agendaRepo, regRepo, userRepo)
	jobSvc := service.NewJobService(jobRepo, jobAppRepo, companyRepo, userRepo, notifSvc)
	reportSvc := service.NewReportService(reportRepo)
	adminSvc := service.NewAdminService(adminRepo, reportRepo, categoryRepo, logRepo, notifSvc)
	announcementSvc := service.NewAnnouncementService(announcementRepo, userRepo, notifSvc, adminSvc)
	recCtx, recCancel := context.WithTimeout(context.Background(), 5*time.Second)
	recommendSvc := service.NewRecommendationServiceWithRedis(recCtx, mentorRepo, redisClient)
	recCancel()
	profileSvc.SetCorpusInvalidator(recommendSvc.InvalidateCorpus)
	mentorSvc := service.NewMentorService(profileRepo, mentorRepo, mentorRequestRepo, mentoringSessionRepo, recommendSvc, userRepo, notifSvc)
	followSvc := service.NewFollowService(followRepo, userRepo, notifSvc)
	messageSvc := service.NewMessageService(messageRepo, followRepo)
	analyticsSvc := service.NewAnalyticsService(analyticsRepo)
	evalSvc := service.NewEvaluationService(mentorRequestRepo, mentorSvc, userRepo, profileRepo)
	pageViewBatcher := middleware.NewPageViewBatcher(analyticsRepo, 5*time.Second, 100)

	// ── Controllers ───────────────────────────────────────────────────────────
	return &AppContainer{
		UserRepo:         userRepo,
		AnalyticsRepo:    analyticsRepo,
		PageViewBatcher:  pageViewBatcher,
		NotifSvc:         notifSvc,
		AnnouncementSvc:  announcementSvc,
		MessageSvc:       messageSvc,
		RecommendSvc:     recommendSvc,
		AuthCtrl:         controllers.NewAuthController(authSvc),
		ProfileCtrl:      controllers.NewProfileController(profileSvc),
		DirectoryCtrl:    controllers.NewDirectoryController(profileSvc, portfolioSvc),
		CompanyCtrl:      controllers.NewCompanyController(companySvc),
		PortfolioCtrl:    controllers.NewPortfolioController(portfolioSvc),
		FeedCtrl:         controllers.NewFeedController(feedSvc),
		GroupCtrl:        controllers.NewGroupController(groupSvc),
		EventCtrl:        controllers.NewEventController(eventSvc),
		JobCtrl:          controllers.NewJobController(jobSvc),
		ReportCtrl:       controllers.NewReportController(reportSvc),
		AdminCtrl:        controllers.NewAdminController(adminSvc, profileSvc),
		MentorCtrl:       controllers.NewMentorController(mentorSvc),
		FollowCtrl:       controllers.NewFollowController(followSvc),
		MessageCtrl:      controllers.NewMessageController(messageSvc),
		NotifCtrl:        controllers.NewNotificationController(notifSvc),
		ActivityCtrl:     controllers.NewActivityController(eventSvc, jobSvc, groupSvc),
		AnalyticsCtrl:    controllers.NewAnalyticsController(analyticsSvc),
		EvalCtrl:         controllers.NewEvaluationController(evalSvc),
		AnnouncementCtrl: controllers.NewAnnouncementController(announcementSvc),
	}
}
