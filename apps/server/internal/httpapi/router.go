package httpapi

import (
	"database/sql"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/cors"
	"gorm.io/gorm"
	"lure.local/server/internal/ai"
	"lure.local/server/internal/arena"
	"lure.local/server/internal/auth"
	"lure.local/server/internal/challenge"
	"lure.local/server/internal/classroom"
	"lure.local/server/internal/config"
	"lure.local/server/internal/database"
	"lure.local/server/internal/instances"
	"lure.local/server/internal/learning"
	"lure.local/server/internal/model"
	"lure.local/server/internal/notification"
	"lure.local/server/internal/submission"
	"lure.local/server/internal/training"
)

type Dependencies struct {
	Database        *sql.DB
	ORM             *gorm.DB
	Submissions     *submission.Service
	AI              *ai.Service
	Instances       *instances.Service
	Version         string
	CORSOrigins     []string
	Auth            config.AuthConfig
	BackupDir       string
	AIConfiguration *ai.Configuration
}

func NewRouter(deps Dependencies) *chi.Mux {
	authRoutes := authHandler{service: auth.NewService(deps.ORM, deps.Auth.SessionTTL), config: deps.Auth}
	classes := classHandler{service: classroom.NewService(deps.ORM)}
	trainings := trainingHandler{service: training.NewService(deps.ORM)}
	challenges := challengeHandler{service: challenge.NewService(deps.ORM)}
	submissions := submissionHandler{service: deps.Submissions}
	aiReports := aiHandler{service: deps.AI}
	learningViews := learningHandler{service: learning.NewService(deps.ORM), wakeProfile: deps.AI.WakeProfileMaintenance}
	notifications := notificationHandler{service: notification.NewService(deps.ORM)}
	arenaInstances := instanceHandler{service: deps.Instances}
	admin := adminHandler{db: deps.ORM, backupDir: deps.BackupDir, ai: deps.AI, configuration: deps.AIConfiguration}
	if deps.BackupDir != "" {
		admin.backup = database.NewBackupService(deps.Database, deps.ORM, deps.BackupDir)
	}
	router := chi.NewRouter()
	router.Use(middleware.RequestID)
	router.Use(middleware.Logger)
	router.Use(middleware.Recoverer)
	// Model calls have their own 80-second cap; allow a small delivery margin.
	router.Use(middleware.Timeout(100 * time.Second))
	router.Use(allowedOriginGuard(deps.CORSOrigins))
	router.Use(cors.Handler(cors.Options{
		AllowedOrigins:   deps.CORSOrigins,
		AllowedMethods:   []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"},
		AllowedHeaders:   []string{"Accept", "Authorization", "Content-Type", "X-Request-ID"},
		ExposedHeaders:   []string{"X-Request-ID"},
		AllowCredentials: true,
		MaxAge:           300,
	}))

	router.Route("/api/v1", func(api chi.Router) {
		api.Method(http.MethodGet, "/health/live", livenessHandler{version: deps.Version})
		api.Method(http.MethodGet, "/health/ready", readinessHandler{database: deps.Database, version: deps.Version})
		api.Method(http.MethodGet, "/health", healthHandler{database: deps.Database, version: deps.Version})

		api.Post("/auth/login", authRoutes.login)
		api.Post("/auth/desktop/login", authRoutes.desktopLogin)
		api.Post("/auth/logout", authRoutes.logout)
		api.With(authRoutes.authenticate).Get("/auth/me", authRoutes.me)

		api.Group(func(protected chi.Router) {
			protected.Use(authRoutes.authenticate)
			protected.Route("/admin", func(routes chi.Router) {
				routes.Use(requireRoles(model.RoleAdmin))
				routes.Get("/overview", admin.overview)
				routes.Post("/backup", admin.downloadBackup)
				routes.Get("/contact", admin.contact)
				routes.Get("/accounts", admin.accounts)
				routes.Post("/accounts", admin.createAccounts)
				routes.Patch("/accounts/status", admin.setAccountStatus)
				routes.Post("/accounts/preview", admin.parseRoster)
				routes.Get("/ai-presets", admin.presets)
				routes.Put("/ai-presets", admin.selectPreset)
			})
			protected.Get("/classes", classes.list)
			protected.With(requireRoles(model.RoleTeacher)).Get("/students", classes.students)
			protected.With(requireRoles(model.RoleTeacher)).Post("/classes", classes.create)
			protected.With(requireRoles(model.RoleTeacher)).Patch("/classes/{classId}", classes.update)
			protected.With(requireRoles(model.RoleTeacher)).Get("/classes/{classId}/members", classes.members)
			protected.With(requireRoles(model.RoleTeacher)).Post("/classes/{classId}/members", classes.addMember)
			protected.With(requireRoles(model.RoleTeacher)).Delete("/classes/{classId}/members/{userId}", classes.removeMember)
			protected.With(requireRoles(model.RoleTeacher)).Get("/classes/{classId}/analytics", classes.analytics)
			protected.With(requireRoles(model.RoleTeacher)).Get("/classes/{classId}/smart-analytics", classes.smartAnalytics)
			protected.With(requireRoles(model.RoleTeacher)).Get("/classes/{classId}/analytics.csv", classes.analyticsCSV)
			protected.Get("/trainings", trainings.list)
			protected.Get("/trainings/{trainingId}", trainings.get)
			protected.Get("/trainings/{trainingId}/challenges", trainings.listChallenges)
			protected.With(requireRoles(model.RoleTeacher)).Post("/trainings/{trainingId}/challenges", trainings.addChallenge)
			protected.With(requireRoles(model.RoleTeacher)).Patch("/trainings/{trainingId}/challenges/{trainingChallengeId}", trainings.updateChallenge)
			protected.With(requireRoles(model.RoleTeacher)).Delete("/trainings/{trainingId}/challenges/{trainingChallengeId}", trainings.removeChallenge)
			protected.With(requireRoles(model.RoleTeacher)).Post("/classes/{classId}/trainings", trainings.create)
			protected.With(requireRoles(model.RoleTeacher)).Patch("/trainings/{trainingId}", trainings.update)

			protected.Route("/challenges", func(challengeRoutes chi.Router) {
				challengeRoutes.Get("/", challenges.list)
				challengeRoutes.With(requireRoles(model.RoleTeacher)).Get("/docker", challenges.listDocker)
				challengeRoutes.With(requireRoles(model.RoleTeacher)).Post("/docker", challenges.createDocker)
				challengeRoutes.With(requireRoles(model.RoleTeacher)).Patch("/docker/{challengeId}", challenges.updateDocker)
				challengeRoutes.With(requireRoles(model.RoleTeacher)).Post("/docker/{challengeId}/publish", challenges.publishDocker)
				challengeRoutes.Get("/{challengeId}", challenges.get)
				challengeRoutes.With(requireRoles(model.RoleTeacher)).Delete("/{challengeId}", challenges.delete)
			})
			protected.With(requireRoles(model.RoleStudent, model.RoleTeacher)).Get("/challenge-attachments/{revisionId}", arenaInstances.staticAttachment)
			protected.With(requireRoles(model.RoleStudent, model.RoleTeacher)).Post("/submissions", submissions.create)
			protected.With(requireRoles(model.RoleStudent)).Post("/arena/instances", arenaInstances.create)
			protected.With(requireRoles(model.RoleTeacher)).Get("/arena/instances/summary", arenaInstances.summary)
			protected.With(requireRoles(model.RoleTeacher)).Get("/arena/instances/running", arenaInstances.running)
			protected.With(requireRoles(model.RoleStudent, model.RoleTeacher)).Get("/arena/instances/{instanceId}", arenaInstances.get)
			protected.With(requireRoles(model.RoleStudent, model.RoleTeacher)).Get("/arena/instances/{instanceId}/content", arenaInstances.content)
			protected.With(requireRoles(model.RoleStudent, model.RoleTeacher)).Get("/arena/instances/{instanceId}/runtime-close.js", arenaInstances.runtimeCloseScript)
			// Chat clients and manual edits often strip the trailing slash; a
			// bare /proxy would otherwise fall through to the router's plain
			// "404 page not found", which looks like a broken challenge.
			protected.With(requireRoles(model.RoleStudent, model.RoleTeacher)).Get("/arena/instances/{instanceId}/proxy", arenaInstances.proxyRedirect)
			for _, method := range arena.SupportedProxyMethods {
				protected.With(requireRoles(model.RoleStudent, model.RoleTeacher)).Method(method, "/arena/instances/{instanceId}/proxy/", http.HandlerFunc(arenaInstances.proxy))
			}
			// Challenge links are relative to the proxy root and may contain
			// multiple path segments, for example /debug/status. A named Chi
			// URL parameter only matches one segment; the trailing wildcard is
			// required to forward the complete path to the challenge runtime.
			for _, method := range arena.SupportedProxyMethods {
				protected.With(requireRoles(model.RoleStudent, model.RoleTeacher)).Method(method, "/arena/instances/{instanceId}/proxy/*", http.HandlerFunc(arenaInstances.proxy))
			}
			protected.With(requireRoles(model.RoleStudent, model.RoleTeacher)).Post("/arena/instances/{instanceId}/release", arenaInstances.release)
			protected.With(requireRoles(model.RoleStudent, model.RoleTeacher)).Delete("/arena/instances/{instanceId}", arenaInstances.destroy)
			protected.With(requireRoles(model.RoleTeacher)).Post("/arena/test-instances", arenaInstances.createTest)
			protected.With(requireRoles(model.RoleStudent)).Post("/ai/reviews", aiReports.createReview)
			protected.With(requireRoles(model.RoleStudent)).Post("/ai/learning-plans", aiReports.createLearningPlan)
			protected.With(requireRoles(model.RoleStudent)).Get("/learning/overview", learningViews.overview)
			protected.With(requireRoles(model.RoleStudent)).Patch("/learning/profile", learningViews.updateGoal)
			protected.With(requireRoles(model.RoleStudent)).Get("/learning/knowledge-points/{knowledgePointId}/challenges", learningViews.knowledgePointChallenges)
			protected.With(requireRoles(model.RoleTeacher)).Post("/ai/class-analyses", aiReports.createClassAnalysis)
			protected.Route("/ai/questions", func(questionRoutes chi.Router) {
				questionRoutes.Use(requireRoles(model.RoleStudent, model.RoleTeacher))
				questionRoutes.Post("/generate", aiReports.generateQuestion)
				questionRoutes.Post("/deploy", aiReports.deployQuestion)
			})
			protected.Route("/ai/knowledge", func(knowledgeRoutes chi.Router) {
				knowledgeRoutes.Use(requireRoles(model.RoleTeacher))
				knowledgeRoutes.Post("/sources", aiReports.createKnowledgeSource)
			})
			protected.With(requireRoles(model.RoleStudent, model.RoleTeacher)).Post("/ai/chat", aiReports.chat)
			protected.With(requireRoles(model.RoleStudent, model.RoleTeacher)).Get("/ai/conversations", aiReports.listConversations)
			protected.With(requireRoles(model.RoleStudent, model.RoleTeacher)).Get("/ai/conversations/{conversationId}", aiReports.getConversation)
			protected.With(requireRoles(model.RoleStudent, model.RoleTeacher)).Delete("/ai/conversations/{conversationId}", aiReports.deleteConversation)
			protected.Get("/ai/reports", aiReports.listReports)
			protected.Get("/ai/reports/{aiReportId}", aiReports.getReport)
			protected.Get("/notifications", notifications.list)
			protected.With(requireRoles(model.RoleTeacher)).Post("/notifications", notifications.send)
			protected.With(requireRoles(model.RoleStudent)).Patch("/notifications/{notificationId}/read", notifications.markRead)
			protected.With(requireRoles(model.RoleTeacher)).Delete("/notifications/{notificationId}", notifications.delete)
		})
	})

	return router
}
