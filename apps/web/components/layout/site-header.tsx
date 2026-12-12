import Link from "next/link";

export function SiteHeader() {
  return <header className="site-header"><Link className="site-brand" href="/"><span>L</span><strong>LURE</strong></Link></header>;
}
