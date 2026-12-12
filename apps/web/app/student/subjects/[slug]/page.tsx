import { StudentSubjectDetail } from "@/components/student/student-subject-detail";
import { subjectSlugs } from "@/lib/student-subjects";

export const metadata = { title: "学科体系" };

export function generateStaticParams() {
  return subjectSlugs.map((slug) => ({ slug }));
}

export default async function SubjectDetailPage({ params }: { params: Promise<{ slug: string }> }) {
  const { slug } = await params;
  return <StudentSubjectDetail slug={slug} />;
}
