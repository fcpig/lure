import Link from "next/link";
import { subjectTree, type SubjectNode } from "@/lib/student-subjects";

function TreeBranch({ node, depth = 0 }: { node: SubjectNode; depth?: number }) {
  const hasChildren = Boolean(node.children?.length);
  return (
    <li className={`subject-tree__item subject-tree__item--level-${depth}`}>
      {node.slug ? (
        <Link className="subject-tree__leaf" href={`/student/subjects/${node.slug}`}>
          <span className="subject-tree__dot" />
          <span>{node.label}</span>
          <small>进入学习 →</small>
        </Link>
      ) : (
        <div className="subject-tree__node"><span className="subject-tree__dot" />{node.label}</div>
      )}
      {hasChildren ? <ul>{node.children?.map((child) => <TreeBranch depth={depth + 1} key={child.label} node={child} />)}</ul> : null}
    </li>
  );
}

export function StudentSubjectMap() {
  return (
    <section className="subject-map" aria-labelledby="subject-map-title">
      <header className="subject-map__header">
        <div>
          <h1 id="subject-map-title">学科体系</h1>
          <p>沿知识脉络建立基础能力。展开分支，选择最末级主题开始学习。</p>
        </div>
        <div className="subject-map__legend"><i />知识路径 <span>·</span> 可进入主题</div>
      </header>
      <div className="subject-map__roots">
        {subjectTree.map((root, index) => (
          <article className="subject-map__root" key={root.label}>
            <div className="subject-map__root-head"><span>0{index + 1}</span><div><h2>{root.label}</h2><p>{root.description}</p></div></div>
            <ul className="subject-tree"><TreeBranch node={root} /></ul>
          </article>
        ))}
      </div>
    </section>
  );
}
