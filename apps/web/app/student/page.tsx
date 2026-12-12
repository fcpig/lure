import { Suspense } from "react";

import { StudentDashboard } from "@/components/student/student-dashboard";

export const metadata = { title: "学生工作台" };

export default function StudentPage() {
  return (
    <Suspense fallback={null}>
      <StudentDashboard />
    </Suspense>
  );
}
