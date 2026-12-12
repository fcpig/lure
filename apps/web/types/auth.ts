export type UserRole = "student" | "teacher" | "admin";

export type CurrentUser = {
  id: string;
  username: string;
  email: string;
  role: UserRole;
};

export type LoginResponse = {
  user: CurrentUser;
  expiresAt: string;
};
