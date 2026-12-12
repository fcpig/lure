import type { UserRole } from "@/types/auth";

export type ClassSummary = {
  id: string;
  name: string;
  description: string;
  ownerId: string;
  archived: boolean;
  memberCount: number;
};

export type ClassMember = { id: string; username: string; email: string };

export type ManagedUser = {
  id: string;
  username: string;
  email: string;
  role: UserRole;
  disabled: boolean;
};

export type AuditLog = {
  id: string;
  action: string;
  target: string;
  targetId?: string;
  detail?: string;
  createdAt: string;
};

export type ItemResponse<T> = { items: T[] };

export type TrainingStatus = "draft" | "upcoming" | "active" | "closed" | "archived";

export type TrainingSummary = {
  id: string;
  classId: string;
  className: string;
  title: string;
  description: string;
  learningObjective?: string;
  openAt?: string;
  deadline?: string;
  status: TrainingStatus;
  challengeCount: number;
  completedChallenges: number;
};

export type ClassAnalytics = {
  classId: string;
  memberCount: number;
  trainingCount: number;
  publishedTrainings: number;
  expectedCompletions: number;
  solvedCount: number;
  completionRate: number;
  averageSolveMinutes: number;
  wrongSubmissions: number;
  trainings: Array<{
    id: string;
    title: string;
    status: string;
    challengeCount: number;
    expectedCompletions: number;
    solvedCount: number;
    completionRate: number;
    wrongSubmissions: number;
  }>;
  students: Array<{
    id: string;
    username: string;
    solvedCount: number;
    wrongSubmissions: number;
  }>;
};

export type AIReportKind = "training_review" | "class_analysis" | "student_learning_plan";

export type AIReport = {
  id: string;
  kind: AIReportKind;
  subjectId: string;
  status: "pending" | "running" | "completed" | "failed";
  content?: string;
  modelVersion?: string;
  promptVersion?: string;
  failureReason?: string;
  createdAt: string;
  updatedAt: string;
};

export type ChallengeType = "url" | "static_attachment" | "static_container" | "dynamic_container";
export type ChallengeDifficulty = "easy" | "medium" | "hard";

export type ChallengeStats = {
  solvedCount: number;
  attemptedCount: number;
};

export type ChallengeSummary = {
  id: string;
  code?: string;
  title: string;
  category: string;
  type: ChallengeType;
  difficulty: ChallengeDifficulty;
  version: number;
  currentRevisionId: string;
  updatedAt: string;
  stats?: ChallengeStats;
  visibility?: "personal" | "public";
  owned?: boolean;
};

export type ChallengeRevision = {
  id: string;
  challengeId: string;
  version: number;
  title: string;
  description: string;
  category: string;
  type: ChallengeType;
  difficulty: ChallengeDifficulty;
  hasFlag: boolean;
  accessUrl?: string;
  createdAt: string;
  updatedAt: string;
};

export type ChallengeDetail = {
  id: string;
  code?: string;
  currentRevisionId?: string;
  /** 恰好存在一个关联题单时返回；题库自由练习不依赖它。 */
  trainingChallengeId?: string;
  revisions: ChallengeRevision[];
};

export type TrainingChallengeView = {
  id: string;
  code?: string;
  trainingId: string;
  challengeRevisionId: string;
  position: number;
  knowledgePointIds: string[];
  title: string;
  description?: string;
  category: string;
  type: ChallengeType;
  difficulty: ChallengeDifficulty;
  accessUrl?: string;
  myProgress?: { id?: string; status: "pending" | "solved"; solvedAt?: string };
  stats?: { solvedCount: number; attemptedCount: number };
};

export type SubmissionResponse = {
  id: string;
  result: "correct" | "wrong" | "duplicate" | "rate_limited";
  challengeSolved: boolean;
  profileUpdateQueued: boolean;
  submittedAt: string;
};

export type ChatMessage = {
  id: string;
  role: "user" | "assistant";
  content: string;
  createdAt: string;
  /** `status` is used only by the optimistic streaming message on the client. */
  sources?: Array<{ name: string; chapter: string; locator?: string; excerpt?: string; status?: "searching" }>;
};

export type DockerChallenge = {
  id: string;
  revisionId: string;
  title: string;
  description: string;
  category: string;
  difficulty: ChallengeDifficulty;
  image: string;
  port: number;
  allowedMethods: Array<"GET" | "HEAD" | "POST" | "PUT" | "PATCH" | "DELETE" | "OPTIONS">;
  version: number;
  status: "draft" | "testing" | "published" | "archived";
	updatedAt: string;
	testedAt?: string;
	published: boolean;
  teachingGuide: DockerTeachingGuide;
};

export type DockerGuideStep = { action: string; evidence: string };

export type DockerTeachingGuide = {
  principles: string;
  learningObjectives: string;
  environment: string;
  keyObservations: string;
  steps: DockerGuideStep[];
  commonPitfalls: string;
  hintStrategy: string;
};

export type SmartClassAnalytics = {
  classId: string;
  memberCount: number;
  solvedCount: number;
  completionRate: number;
  averageSolveMinutes: number;
  wrongSubmissions: number;
  categories: Array<{
    category: string;
    attemptedCount: number;
    solvedCount: number;
    completionRate: number;
  }>;
  dailySolves: Array<{ date: string; solvedCount: number }>;
  students: Array<{
    id: string;
    username: string;
    solvedCount: number;
    wrongSubmissions: number;
    completedChallenges: Array<{ title: string; category: string; solvedAt: string; submissionCount: number }>;
  }>;
};

export type StudentLearningOverview = {
  solvedCount: number;
  attemptedCount: number;
  independentSolvedCount: number;
  profile?: {
    summary: string;
    focusAreas: string[];
    goals: string[];
    preferences: string[];
    updatedAt?: string;
  };
  categories: Array<{
    category: string;
    attemptedCount: number;
    solvedCount: number;
    classAverageRate: number;
  }>;
  recentSolves: Array<{ progressId: string; title: string; category: string; difficulty: string; solvedAt: string }>;
  nextChallenges: Array<{
    trainingChallengeId: string;
    trainingId: string;
    title: string;
    category: string;
    difficulty: string;
  }>;
  recommendedChallenge?: {
    trainingChallengeId: string;
    trainingId: string;
    title: string;
    category: string;
    difficulty: string;
  };
  recommendationReason?: string;
  todayPlan?: AIReport;
  canGeneratePlan: boolean;
};

export type SentNotification = {
  id: string;
  title: string;
  content: string;
  targetType: "all" | "class";
  targetId?: string;
  targetName: string;
  recipientCount: number;
  readCount: number;
  createdAt: string;
};

export type ReceivedNotification = {
  id: string;
  title: string;
  content: string;
  senderName: string;
  readAt?: string;
  createdAt: string;
};

export type ChatConversationSummary = {
  id: string;
  kind: "general";
  title: string;
  channel: "web" | "desktop";
  mode?: "guide" | "screenshot";
  updatedAt: string;
};

export type ChatConversationDetail = {
  id: string;
  title: string;
  channel: "web" | "desktop";
  mode?: "guide" | "screenshot";
  trainingChallengeId?: string;
  challengeRevisionId?: string;
  messages: ChatMessage[];
};

export type GeneralChatTurn = {
  conversationId: string;
  userMessage: ChatMessage;
  assistantMessage: ChatMessage;
};

export type QuestionArtifact =
  | {
      status: "generated";
      title: string;
      fileName: string;
      language: "html" | "json";
      summary: string;
      content: string;
      sources?: Array<{ name: string; origin: "attachment" | "knowledge_base" }>;
      deployment: QuestionDeploymentPlan;
    }
  | { status: "unsupported"; message: string };

export type QuestionDeploymentPlan = {
  difficulty: "easy" | "medium" | "hard";
  accessMode: "shared" | "private";
  durationPreset: "thirty_nine_minutes" | "fifty_nine_minutes" | "eighty_nine_minutes";
  displayDurationMinutes: 39 | 59 | 89;
  runtimeDurationMinutes: 39 | 59 | 89;
  resourceTier: "small" | "standard" | "large";
  cpuDeciCores: number;
  memoryMb: number;
  runtimeTemplate: "static_html_nginx" | "basic_web_python" | "file_download_python";
  imageStatus: "pending" | "ready";
  deployable: boolean;
};

export type ArenaInstanceView = {
  id: string;
  challengeRevisionId: string;
  provider: string;
  status: "pending" | "running" | "deleting" | "cleanup_failed" | "failed" | "expired" | "destroyed";
  entryUrl?: string;
  startedAt?: string;
  expiresAt?: string;
  failureCode?: "instance_start_failed" | "instance_cleanup_failed" | "instance_reservation_timeout" | "daily_arena_start_limit";
};

export type ArenaRuntimeSummary = { running: number; overdue: number; cleanupFailed: number };

export type ArenaRuntimeInstance = {
  id: string;
  challengeTitle: string;
  studentUsername: string;
  startedAt?: string;
};

export type QuestionDeploymentResult = {
  id: string;
  challengeId: string;
  revisionId: string;
  deployedAt: string;
  deployment: QuestionDeploymentPlan;
};
