package model

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type Base struct {
	ID        string    `gorm:"type:char(36);primaryKey" json:"id"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

func (base *Base) BeforeCreate(_ *gorm.DB) error {
	if base.ID == "" {
		base.ID = uuid.NewString()
	}
	return nil
}

type User struct {
	Base
	Username     string `gorm:"size:64;uniqueIndex;not null" json:"username"`
	Email        string `gorm:"size:255;uniqueIndex;not null" json:"email"`
	PasswordHash string `gorm:"size:255;not null" json:"-"`
	Role         string `gorm:"size:24;index;not null" json:"role"`
	Disabled     bool   `gorm:"not null;default:false" json:"disabled"`
}

const (
	RoleStudent = "student"
	RoleTeacher = "teacher"
	RoleAdmin   = "admin"
)

type Session struct {
	Base
	UserID    string    `gorm:"type:char(36);index;not null" json:"userId"`
	TokenHash string    `gorm:"size:64;uniqueIndex;not null" json:"-"`
	ExpiresAt time.Time `gorm:"index;not null" json:"expiresAt"`
	User      User      `gorm:"foreignKey:UserID;references:ID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE" json:"-"`
}

// Only the preset identifier is stored; provider credentials stay in the environment.
type AIModelSelection struct {
	ID       uint   `gorm:"primaryKey"`
	PresetID string `gorm:"size:64;not null"`
}

type AuditLog struct {
	Base
	ActorID  *string `gorm:"type:char(36);index" json:"actorId,omitempty"`
	Action   string  `gorm:"size:64;index;not null" json:"action"`
	Target   string  `gorm:"size:48;index;not null" json:"target"`
	TargetID string  `gorm:"type:char(36);index" json:"targetId,omitempty"`
	Detail   string  `gorm:"size:255" json:"detail,omitempty"`
	Actor    *User   `gorm:"foreignKey:ActorID;references:ID;constraint:OnUpdate:CASCADE,OnDelete:SET NULL" json:"-"`
}

type Class struct {
	Base
	Name        string `gorm:"size:120;not null" json:"name"`
	Description string `gorm:"type:text" json:"description"`
	OwnerID     string `gorm:"type:char(36);index;not null" json:"ownerId"`
	Archived    bool   `gorm:"not null;default:false" json:"archived"`
	Owner       User   `gorm:"foreignKey:OwnerID;references:ID;constraint:OnUpdate:CASCADE,OnDelete:RESTRICT" json:"-"`
}

type ClassMembership struct {
	Base
	ClassID string `gorm:"type:char(36);not null;uniqueIndex:idx_class_member" json:"classId"`
	UserID  string `gorm:"type:char(36);not null;uniqueIndex:idx_class_member;uniqueIndex:idx_student_single_class" json:"userId"`
	Role    string `gorm:"size:24;not null" json:"role"`
	Class   Class  `gorm:"foreignKey:ClassID;references:ID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE" json:"-"`
	User    User   `gorm:"foreignKey:UserID;references:ID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE" json:"-"`
}

type Challenge struct {
	Base
	Code    string `gorm:"size:32;index" json:"code,omitempty"`
	OwnerID string `gorm:"type:char(36);index;not null" json:"ownerId"`
	// SystemOwned separates the immutable built-in catalog from historical
	// teacher-authored challenges that may still be referenced by old training
	// records. Catalog migrations must never delete those learning records.
	SystemOwned bool `gorm:"not null;default:false;index" json:"-"`
	// Visibility keeps student-generated practice isolated to its owner while
	// preserving the existing public catalog and teacher-authored questions.
	Visibility        string             `gorm:"size:16;index;not null;default:public" json:"visibility"`
	CurrentRevisionID *string            `gorm:"type:char(36)" json:"currentRevisionId,omitempty"`
	Owner             User               `gorm:"foreignKey:OwnerID;references:ID;constraint:OnUpdate:CASCADE,OnDelete:RESTRICT" json:"-"`
	CurrentRevision   *ChallengeRevision `gorm:"foreignKey:CurrentRevisionID;references:ID;constraint:OnUpdate:CASCADE,OnDelete:SET NULL" json:"-"`
}

const (
	ChallengeVisibilityPublic   = "public"
	ChallengeVisibilityPersonal = "personal"
)

const (
	ChallengeTypeStaticAttachment = "static_attachment"
	ChallengeTypeStaticContainer  = "static_container"
	ChallengeTypeDynamicContainer = "dynamic_container"
	ChallengeTypeURL              = "url"
)

const (
	RevisionDraft     = "draft"
	RevisionTesting   = "testing"
	RevisionPublished = "published"
	RevisionArchived  = "archived"
)

type ChallengeRevision struct {
	Base
	ChallengeID     string `gorm:"type:char(36);not null;uniqueIndex:idx_challenge_version" json:"challengeId"`
	Version         int    `gorm:"not null;uniqueIndex:idx_challenge_version" json:"version"`
	Title           string `gorm:"size:160;not null" json:"title"`
	Description     string `gorm:"type:text;not null" json:"description"`
	Category        string `gorm:"size:32;index;not null" json:"category"`
	Type            string `gorm:"size:32;index;not null" json:"type"`
	Difficulty      string `gorm:"size:24;not null" json:"difficulty"`
	Status          string `gorm:"size:24;index;not null" json:"status"`
	Image           string `gorm:"size:255" json:"image,omitempty"`
	ImageDigest     string `gorm:"size:255" json:"imageDigest,omitempty"`
	RuntimeTemplate string `gorm:"size:48;index" json:"runtimeTemplate,omitempty"`
	// ProxyMethods is a normalized comma-separated allow-list for requests
	// forwarded to an isolated runtime. It is server-authored from the reviewed
	// challenge template and never copied from a student request.
	ProxyMethods string `gorm:"size:64" json:"-"`
	ExposePort   int    `json:"exposePort,omitempty"`
	CPUDeciCores int    `json:"cpuDeciCores,omitempty"`
	MemoryMB     int    `json:"memoryMb,omitempty"`
	StorageMB    int    `json:"storageMb,omitempty"`
	NetworkMode  string `gorm:"size:24" json:"networkMode,omitempty"`
	AccessURL    string `gorm:"size:512" json:"accessUrl,omitempty"`
	// TestedAt records that the current draft reached a running verification
	// instance. Editing the draft clears it, so publication always refers to
	// the exact image and teaching guide the teacher last checked.
	TestedAt  *time.Time `json:"testedAt,omitempty"`
	FlagHash  string     `gorm:"size:255" json:"-"`
	Challenge Challenge  `gorm:"foreignKey:ChallengeID;references:ID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE" json:"-"`
}

// ChallengeRuntimeAsset stores teacher-reviewed data mounted into one audited
// arena template: either a static HTML page or a declarative basic-web
// scenario. It is never exposed by challenge read APIs.
type ChallengeRuntimeAsset struct {
	Base
	RevisionID string            `gorm:"type:char(36);not null;uniqueIndex" json:"revisionId"`
	FileName   string            `gorm:"size:255;not null" json:"fileName"`
	Content    string            `gorm:"type:mediumtext;not null" json:"-"`
	AccessMode string            `gorm:"size:24;not null;default:private" json:"accessMode"`
	Revision   ChallengeRevision `gorm:"foreignKey:RevisionID;references:ID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE" json:"-"`
}

// ChallengeFlag stores the one final Flag configured for a frozen revision.
// Only its hash is persisted; public APIs expose only whether it is configured.
type ChallengeFlag struct {
	Base
	RevisionID  string            `gorm:"type:char(36);not null;uniqueIndex:idx_revision_single_flag;uniqueIndex:idx_revision_flag_code;uniqueIndex:idx_revision_flag_position;index" json:"revisionId"`
	Code        string            `gorm:"size:32;not null;uniqueIndex:idx_revision_flag_code" json:"code"`
	Name        string            `gorm:"size:160;not null" json:"name"`
	Description string            `gorm:"type:text;not null" json:"description"`
	AnswerHash  string            `gorm:"size:64;not null" json:"-"`
	Position    int               `gorm:"not null;uniqueIndex:idx_revision_flag_position" json:"position"`
	Final       bool              `gorm:"not null;default:false" json:"final"`
	Revision    ChallengeRevision `gorm:"foreignKey:RevisionID;references:ID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE" json:"-"`
}

// ChallengeTeachingGuide is the private teaching snapshot for exactly one
// challenge revision. It is returned only through teacher challenge
// management views and is never embedded in student challenge responses.
// Mutability follows the owning revision: draft/testing guides may change,
// while published/archived guides are frozen.
type ChallengeTeachingGuide struct {
	Base
	RevisionID           string            `gorm:"type:char(36);uniqueIndex;not null" json:"revisionId"`
	Principles           string            `gorm:"type:text;not null" json:"principles"`
	LearningObjectives   string            `gorm:"type:text;not null" json:"learningObjectives"`
	Environment          string            `gorm:"type:text;not null" json:"environment"`
	KeyObservations      string            `gorm:"type:text;not null" json:"keyObservations"`
	RecommendedSolution  string            `gorm:"type:text;not null" json:"recommendedSolution"`
	AlternativeSolutions string            `gorm:"type:text;not null" json:"alternativeSolutions"`
	CommonPitfalls       string            `gorm:"type:text;not null" json:"commonPitfalls"`
	HintStrategy         string            `gorm:"type:text;not null" json:"hintStrategy"`
	GuidanceSteps        string            `gorm:"type:text;not null;default:''" json:"guidanceSteps"`
	ReferenceSolution    string            `gorm:"type:text;not null" json:"referenceSolution"`
	Revision             ChallengeRevision `gorm:"foreignKey:RevisionID;references:ID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE" json:"-"`
}

type ChallengeAttachment struct {
	Base
	RevisionID  string `gorm:"type:char(36);uniqueIndex;not null" json:"revisionId"`
	FileName    string `gorm:"size:255;not null" json:"fileName"`
	ContentType string `gorm:"size:128" json:"contentType,omitempty"`
	SizeBytes   int64  `gorm:"not null" json:"sizeBytes"`
	SHA256      string `gorm:"size:64;not null" json:"sha256"`
	// VerificationHash exists only for historical file-download container
	// revisions. New static attachments carry their final Flag directly and
	// use ChallengeFlag.AnswerHash for submission validation.
	VerificationHash string `gorm:"size:64;not null" json:"-"`
	// StoragePath is an opaque object key in the private attachment store. The
	// platform never serves arbitrary host paths or object-storage URLs.
	StoragePath string            `gorm:"size:512;not null" json:"-"`
	Revision    ChallengeRevision `gorm:"foreignKey:RevisionID;references:ID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE" json:"-"`
}

type Training struct {
	Base
	ClassID           string     `gorm:"type:char(36);index;not null" json:"classId"`
	Title             string     `gorm:"size:160;not null" json:"title"`
	Description       string     `gorm:"type:text" json:"description"`
	LearningObjective string     `gorm:"type:text" json:"learningObjective"`
	OpenAt            *time.Time `json:"openAt,omitempty"`
	Deadline          *time.Time `json:"deadline,omitempty"`
	Status            string     `gorm:"size:24;index;not null" json:"status"`
	Class             Class      `gorm:"foreignKey:ClassID;references:ID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE" json:"-"`
}

const (
	TrainingDraft     = "draft"
	TrainingPublished = "published"
	TrainingArchived  = "archived"
)

type TrainingChallenge struct {
	Base
	TrainingID          string `gorm:"type:char(36);not null;uniqueIndex:idx_training_position" json:"trainingId"`
	ChallengeRevisionID string `gorm:"type:char(36);index;not null" json:"challengeRevisionId"`
	Position            int    `gorm:"not null;uniqueIndex:idx_training_position" json:"position"`
	// KnowledgePointIDsJSON keeps a small, teacher-selected list of subject
	// map leaf IDs. It describes this use of a revision in a training, without
	// changing the immutable challenge revision or historical results.
	KnowledgePointIDsJSON string            `gorm:"type:text;not null;default:'[]'" json:"-"`
	Training              Training          `gorm:"foreignKey:TrainingID;references:ID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE" json:"-"`
	ChallengeRevision     ChallengeRevision `gorm:"foreignKey:ChallengeRevisionID;references:ID;constraint:OnUpdate:CASCADE,OnDelete:RESTRICT" json:"-"`
}

// StudentPracticeEvidence records a student's successful standalone practice.
// It is intentionally separate from StudentChallengeProgress: it never affects
// a teacher's completion rate or appears in class analytics.
type StudentPracticeEvidence struct {
	Base
	StudentID           string            `gorm:"type:char(36);not null;uniqueIndex:idx_student_practice_revision" json:"studentId"`
	ChallengeRevisionID string            `gorm:"type:char(36);not null;uniqueIndex:idx_student_practice_revision;index" json:"challengeRevisionId"`
	Source              string            `gorm:"size:24;not null" json:"source"`
	SolvedAt            time.Time         `gorm:"index;not null" json:"solvedAt"`
	Student             User              `gorm:"foreignKey:StudentID;references:ID;constraint:OnUpdate:CASCADE,OnDelete:RESTRICT" json:"-"`
	ChallengeRevision   ChallengeRevision `gorm:"foreignKey:ChallengeRevisionID;references:ID;constraint:OnUpdate:CASCADE,OnDelete:RESTRICT" json:"-"`
}

const (
	ProgressPending = "pending"
	ProgressSolved  = "solved"
)

type StudentChallengeProgress struct {
	Base
	StudentID           string            `gorm:"type:char(36);not null;uniqueIndex:idx_student_training_challenge" json:"studentId"`
	TrainingChallengeID string            `gorm:"type:char(36);not null;index;uniqueIndex:idx_student_training_challenge" json:"trainingChallengeId"`
	Status              string            `gorm:"size:24;index;not null" json:"status"`
	DynamicFlagHash     string            `gorm:"size:255" json:"-"`
	SolvedAt            *time.Time        `json:"solvedAt,omitempty"`
	Student             User              `gorm:"foreignKey:StudentID;references:ID;constraint:OnUpdate:CASCADE,OnDelete:RESTRICT" json:"-"`
	TrainingChallenge   TrainingChallenge `gorm:"foreignKey:TrainingChallengeID;references:ID;constraint:OnUpdate:CASCADE,OnDelete:RESTRICT" json:"-"`
}

type StudentChallengeFlagProgress struct {
	Base
	ProgressID string                   `gorm:"type:char(36);not null;uniqueIndex:idx_progress_flag" json:"progressId"`
	FlagID     string                   `gorm:"type:char(36);not null;uniqueIndex:idx_progress_flag;index" json:"flagId"`
	SolvedAt   time.Time                `gorm:"not null" json:"solvedAt"`
	Progress   StudentChallengeProgress `gorm:"foreignKey:ProgressID;references:ID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE" json:"-"`
	Flag       ChallengeFlag            `gorm:"foreignKey:FlagID;references:ID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE" json:"-"`
}

const (
	InstancePending       = "pending"
	InstanceRunning       = "running"
	InstanceDeleting      = "deleting"
	InstanceCleanupFailed = "cleanup_failed"
	InstanceFailed        = "failed"
	InstanceExpired       = "expired"
	InstanceDestroyed     = "destroyed"
)

type ArenaInstance struct {
	Base
	ProgressID               *string                   `gorm:"type:char(36);index" json:"progressId,omitempty"`
	OwnerID                  string                    `gorm:"type:char(36);index;not null" json:"-"`
	ChallengeRevisionID      string                    `gorm:"type:char(36);index;not null" json:"challengeRevisionId"`
	DynamicFlagHash          string                    `gorm:"size:64" json:"-"`
	Provider                 string                    `gorm:"size:24;index;not null" json:"provider"`
	ProviderRef              *string                   `gorm:"size:255;uniqueIndex" json:"providerRef,omitempty"`
	Status                   string                    `gorm:"size:24;index;not null" json:"status"`
	EntryURL                 string                    `gorm:"size:512" json:"entryUrl,omitempty"`
	StartedAt                *time.Time                `json:"startedAt,omitempty"`
	ExpiresAt                *time.Time                `gorm:"index" json:"expiresAt,omitempty"`
	FailureReason            string                    `gorm:"type:text" json:"failureReason,omitempty"`
	FailureCode              string                    `gorm:"size:48;index" json:"failureCode,omitempty"`
	CleanupReason            string                    `gorm:"size:24" json:"-"`
	AttachmentDownloads      int                       `gorm:"not null;default:0" json:"-"`
	LastAttachmentDownloadAt *time.Time                `json:"-"`
	Progress                 *StudentChallengeProgress `gorm:"foreignKey:ProgressID;references:ID;constraint:OnUpdate:CASCADE,OnDelete:SET NULL" json:"-"`
	Owner                    User                      `gorm:"foreignKey:OwnerID;references:ID;constraint:OnUpdate:CASCADE,OnDelete:RESTRICT" json:"-"`
	ChallengeRevision        ChallengeRevision         `gorm:"foreignKey:ChallengeRevisionID;references:ID;constraint:OnUpdate:CASCADE,OnDelete:RESTRICT" json:"-"`
}

// StudentDailyArenaUsage prevents repeatedly relaunching short-lived
// containers to bypass per-instance teaching limits.  Day is a Shanghai
// calendar date (YYYY-MM-DD), not a rolling 24-hour window.
type StudentDailyArenaUsage struct {
	Base
	StudentID string `gorm:"type:char(36);not null;uniqueIndex:idx_student_arena_day"`
	Day       string `gorm:"size:10;not null;uniqueIndex:idx_student_arena_day"`
	Starts    int    `gorm:"not null;default:0"`
}

const (
	SubmissionCorrect     = "correct"
	SubmissionWrong       = "wrong"
	SubmissionDuplicate   = "duplicate"
	SubmissionRateLimited = "rate_limited"
)

type Submission struct {
	Base
	ProgressID string                   `gorm:"type:char(36);index;not null" json:"progressId"`
	FlagID     *string                  `gorm:"type:char(36);index" json:"flagId,omitempty"`
	Result     string                   `gorm:"size:24;index;not null" json:"result"`
	AnswerHash string                   `gorm:"size:255;not null" json:"-"`
	Progress   StudentChallengeProgress `gorm:"foreignKey:ProgressID;references:ID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE" json:"-"`
	Flag       *ChallengeFlag           `gorm:"foreignKey:FlagID;references:ID;constraint:OnUpdate:CASCADE,OnDelete:SET NULL" json:"-"`
}

// ChallengeConversation belongs to one student and one frozen training
// challenge revision. It is deliberately separate from progress, submissions
// and reports so AI chat can never become a scoring or analytics input.
type ChallengeConversation struct {
	Base
	StudentID           string            `gorm:"type:char(36);not null;uniqueIndex:idx_student_challenge_conversation" json:"-"`
	TrainingChallengeID string            `gorm:"type:char(36);not null;uniqueIndex:idx_student_challenge_conversation;index" json:"trainingChallengeId"`
	RevisionID          string            `gorm:"type:char(36);not null;index" json:"revisionId"`
	Student             User              `gorm:"foreignKey:StudentID;references:ID;constraint:OnUpdate:CASCADE,OnDelete:RESTRICT" json:"-"`
	TrainingChallenge   TrainingChallenge `gorm:"foreignKey:TrainingChallengeID;references:ID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE" json:"-"`
	Revision            ChallengeRevision `gorm:"foreignKey:RevisionID;references:ID;constraint:OnUpdate:CASCADE,OnDelete:RESTRICT" json:"-"`
}

const (
	ChallengeMessageUser      = "user"
	ChallengeMessageAssistant = "assistant"
)

type ChallengeConversationMessage struct {
	Base
	ConversationID string `gorm:"type:char(36);not null;index" json:"-"`
	Role           string `gorm:"size:16;not null" json:"role"`
	Content        string `gorm:"type:text;not null" json:"content"`
	// Images stores a JSON array of data URLs attached to a user message.
	// mediumtext keeps multi-megabyte base64 payloads within column limits.
	Images       string                `gorm:"type:mediumtext" json:"-"`
	Conversation ChallengeConversation `gorm:"foreignKey:ConversationID;references:ID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE" json:"-"`
}

const (
	ChatChannelWeb     = "web"
	ChatChannelDesktop = "desktop"
)

// ChatConversation is the shared conversation record for both the web AI
// page and LittleLure. Channel keeps the origin explicit while UserID keeps
// every teacher/student history isolated. Desktop conversations may carry a
// training challenge or public revision reference so a resumed desktop guide
// cannot silently switch to a different question.
type ChatConversation struct {
	Base
	UserID              string  `gorm:"type:char(36);not null;index" json:"-"`
	Channel             string  `gorm:"size:16;not null;default:web;index" json:"channel"`
	Mode                string  `gorm:"size:24" json:"mode,omitempty"`
	TrainingChallengeID *string `gorm:"type:char(36);index" json:"trainingChallengeId,omitempty"`
	ChallengeRevisionID *string `gorm:"type:char(36);index" json:"challengeRevisionId,omitempty"`
	// Title is derived from the first user message and is informational only.
	Title             string             `gorm:"size:160;not null" json:"title"`
	User              User               `gorm:"foreignKey:UserID;references:ID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE" json:"-"`
	TrainingChallenge *TrainingChallenge `gorm:"foreignKey:TrainingChallengeID;references:ID;constraint:OnUpdate:CASCADE,OnDelete:SET NULL" json:"-"`
	ChallengeRevision *ChallengeRevision `gorm:"foreignKey:ChallengeRevisionID;references:ID;constraint:OnUpdate:CASCADE,OnDelete:SET NULL" json:"-"`
}

const (
	ChatMessageUser      = "user"
	ChatMessageAssistant = "assistant"
)

type ChatConversationMessage struct {
	Base
	ConversationID string `gorm:"type:char(36);not null;index" json:"-"`
	Role           string `gorm:"size:16;not null" json:"role"`
	Content        string `gorm:"type:text;not null" json:"content"`
	Sources        string `gorm:"type:text" json:"-"`
	// Images stores a JSON array of data URLs attached to a user message.
	// mediumtext keeps multi-megabyte base64 payloads within column limits.
	Images       string           `gorm:"type:mediumtext" json:"-"`
	Conversation ChatConversation `gorm:"foreignKey:ConversationID;references:ID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE" json:"-"`
}

// SystemKnowledgeSource is the platform-owned, read-only RAG corpus used by
// general AI chat. Unlike teacher sources it is safe to retrieve for all users.
type SystemKnowledgeSource struct {
	Key     string `gorm:"size:160;primaryKey" json:"key"`
	Name    string `gorm:"size:255;not null" json:"name"`
	Chapter string `gorm:"size:120;not null" json:"chapter"`
	Content string `gorm:"type:mediumtext;not null" json:"-"`
}

// SystemKnowledgeVector is the derived embedding cache for one chunk of the
// system RAG corpus. Rows are fully rebuildable: they are regenerated whenever
// the source content or the embedding model changes, and hold no data the
// system_knowledge_sources table does not already own.
type SystemKnowledgeVector struct {
	SourceKey   string `gorm:"size:160;primaryKey"`
	ChunkIndex  int    `gorm:"primaryKey"`
	ChunkText   string `gorm:"type:mediumtext;not null"`
	ContentHash string `gorm:"size:64;not null"`
	Model       string `gorm:"size:120;not null"`
	Embedding   []byte `gorm:"type:blob;not null"`
}

// AIKnowledgeSource is a teacher-owned text source used by the lightweight
// RAG pipeline.  It intentionally stores extracted text rather than an
// opaque file upload: this keeps SQLite backups self-contained and lets the
// platform work with any OpenAI-compatible chat model, even one without an
// embeddings endpoint.
type AIKnowledgeSource struct {
	Base
	OwnerID string `gorm:"type:char(36);index;not null" json:"ownerId"`
	Name    string `gorm:"size:255;not null" json:"name"`
	Content string `gorm:"type:mediumtext;not null" json:"-"`
	Owner   User   `gorm:"foreignKey:OwnerID;references:ID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE" json:"-"`
}

const AIQuestionDraftPublished = "published"

// AIQuestionDraft is retained as an internal, idempotent deployment receipt
// for generated questions so existing databases do not need a destructive
// table rewrite. It is not exposed as a draft product or API.
type AIQuestionDraft struct {
	Base
	OwnerID              string     `gorm:"type:char(36);index;not null" json:"ownerId"`
	Status               string     `gorm:"size:24;index;not null" json:"status"`
	Title                string     `gorm:"size:160;not null" json:"title"`
	FileName             string     `gorm:"size:255;not null" json:"fileName"`
	Language             string     `gorm:"size:32;not null" json:"language"`
	Summary              string     `gorm:"type:text;not null" json:"summary"`
	Requirement          string     `gorm:"type:text;not null" json:"requirement"`
	Content              string     `gorm:"type:mediumtext;not null" json:"content"`
	SourcesJSON          string     `gorm:"type:text;not null" json:"-"`
	ReviewJSON           string     `gorm:"type:text;not null" json:"-"`
	DeploymentJSON       string     `gorm:"type:text;not null;default:'{}'" json:"-"`
	PublishedChallengeID *string    `gorm:"type:char(36);index" json:"publishedChallengeId,omitempty"`
	PublishedRevisionID  *string    `gorm:"type:char(36);uniqueIndex" json:"publishedRevisionId,omitempty"`
	PublishedAt          *time.Time `json:"publishedAt,omitempty"`
	Owner                User       `gorm:"foreignKey:OwnerID;references:ID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE" json:"-"`
}

const (
	AIReportKindTrainingReview = "training_review"
	AIReportKindClassAnalysis  = "class_analysis"
	AIReportKindLearningPlan   = "student_learning_plan"
)

const (
	AIReportPending   = "pending"
	AIReportRunning   = "running"
	AIReportCompleted = "completed"
	AIReportFailed    = "failed"
)

type AIReport struct {
	Base
	Kind           string `gorm:"size:32;index;not null" json:"kind"`
	SubjectID      string `gorm:"type:char(36);index;not null" json:"subjectId"`
	ProfileVersion int    `gorm:"not null;default:0" json:"-"`
	Status         string `gorm:"size:24;index;not null" json:"status"`
	Content        string `gorm:"type:text" json:"content,omitempty"`
	ModelVersion   string `gorm:"size:120" json:"modelVersion,omitempty"`
	PromptVersion  string `gorm:"size:120" json:"promptVersion,omitempty"`
	FailureReason  string `gorm:"type:text" json:"failureReason,omitempty"`
}

// StudentLearningProfile is a compact, server-maintained learning context.
// It contains only conclusions useful for future guidance, never raw chat
// messages, submitted Flags, or behavioural event logs.
type StudentLearningProfile struct {
	Base
	StudentID       string     `gorm:"type:char(36);not null;uniqueIndex" json:"-"`
	Summary         string     `gorm:"type:text;not null;default:''" json:"-"`
	FocusAreasJSON  string     `gorm:"type:text;not null;default:'[]'" json:"-"`
	GoalsJSON       string     `gorm:"type:text;not null;default:'[]'" json:"-"`
	PreferencesJSON string     `gorm:"type:text;not null;default:'[]'" json:"-"`
	Version         int        `gorm:"not null;default:1" json:"-"`
	SourceUpdatedAt *time.Time `gorm:"index" json:"-"`
	LastAttemptedAt *time.Time `gorm:"index" json:"-"`
	Student         User       `gorm:"foreignKey:StudentID;references:ID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE" json:"-"`
}

const (
	NotificationTargetAll     = "all"
	NotificationTargetClass   = "class"
	NotificationTargetStudent = "student"
)

// SystemNotification stores one immutable teacher announcement. Recipients
// are expanded at send time so later class membership changes cannot rewrite
// notification history.
type SystemNotification struct {
	Base
	SenderID   string `gorm:"type:char(36);index;not null" json:"senderId"`
	Title      string `gorm:"size:80;not null" json:"title"`
	Content    string `gorm:"type:text;not null" json:"content"`
	TargetType string `gorm:"size:16;index;not null" json:"targetType"`
	TargetID   string `gorm:"type:char(36);index" json:"targetId,omitempty"`
	TargetName string `gorm:"size:120;not null" json:"targetName"`
	Sender     User   `gorm:"foreignKey:SenderID;references:ID;constraint:OnUpdate:CASCADE,OnDelete:RESTRICT" json:"-"`
}

type SystemNotificationRecipient struct {
	Base
	NotificationID string             `gorm:"type:char(36);not null;uniqueIndex:idx_notification_student" json:"notificationId"`
	StudentID      string             `gorm:"type:char(36);not null;uniqueIndex:idx_notification_student;index" json:"studentId"`
	ReadAt         *time.Time         `gorm:"index" json:"readAt,omitempty"`
	Notification   SystemNotification `gorm:"foreignKey:NotificationID;references:ID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE" json:"-"`
	Student        User               `gorm:"foreignKey:StudentID;references:ID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE" json:"-"`
}

type SystemSetting struct {
	Key       string    `gorm:"size:64;primaryKey" json:"key"`
	Value     string    `gorm:"type:text;not null" json:"value"`
	UpdatedAt time.Time `json:"updatedAt"`
}

type BackupRecord struct {
	Base
	Status        string     `gorm:"size:24;index;not null" json:"status"`
	FileName      string     `gorm:"size:255" json:"fileName,omitempty"`
	SizeBytes     int64      `json:"sizeBytes"`
	FailureReason string     `gorm:"type:text" json:"failureReason,omitempty"`
	CompletedAt   *time.Time `json:"completedAt,omitempty"`
}

func Schema() []any {
	return []any{
		&User{}, &Session{}, &AuditLog{}, &Class{}, &ClassMembership{}, &Challenge{}, &ChallengeRevision{}, &ChallengeFlag{}, &ChallengeRuntimeAsset{},
		&ChallengeTeachingGuide{}, &ChallengeAttachment{}, &Training{}, &TrainingChallenge{}, &StudentChallengeProgress{}, &StudentPracticeEvidence{}, &StudentChallengeFlagProgress{}, &ArenaInstance{}, &StudentDailyArenaUsage{},
		&Submission{}, &ChallengeConversation{}, &ChallengeConversationMessage{}, &ChatConversation{}, &ChatConversationMessage{},
		&AIKnowledgeSource{}, &SystemKnowledgeSource{}, &SystemKnowledgeVector{}, &AIQuestionDraft{},
		&AIReport{}, &StudentLearningProfile{}, &SystemNotification{}, &SystemNotificationRecipient{}, &SystemSetting{}, &BackupRecord{},
	}
}
