import Link from 'next/link';

export const metadata = { title: 'Page not found: PlugIt' };

// Static export writes this as 404.html, which static hosts serve for unknown paths.
export default function NotFound() {
  return (
    <>
      <header className="nav wrap">
        <Link className="wordmark" href="/" aria-label="PlugIt home">
          <svg className="plug" viewBox="0 0 32 32" aria-hidden="true">
            <path d="M12 3v7M20 3v7M16 23v9" fill="none" stroke="currentColor" strokeWidth="3" />
            <path d="M7 10h18v5a9 9 0 0 1-18 0z" fill="currentColor" />
          </svg>
          plugit
        </Link>
      </header>
      <main className="hero">
        <div className="hero-copy wrap">
          <h1 className="hero-title">Nothing plugged in here</h1>
          <p className="hero-lead">This page doesn&apos;t exist. The one you want is probably on the home page.</p>
          <div className="hero-actions">
            <Link className="button" href="/">Back to PlugIt</Link>
            <a className="link link-plain" href="https://github.com/swayam5342/plugit">GitHub</a>
          </div>
        </div>
      </main>
    </>
  );
}
