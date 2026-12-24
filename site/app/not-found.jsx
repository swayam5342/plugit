import Plug from '@/components/Plug';
import { asset } from '@/lib';
import MissingPath from '@/components/MissingPath';

export const metadata = { title: 'Page not found: PlugIt' };

// Static export writes this as 404.html, which static hosts serve, with a 404 status, for unknown paths.
export default function NotFound() {
  const home = asset('/');
  return (
    <>
      <header className="nav">
        <div className="wrap nav__bar">
          <a className="skip-link" href="#top">Skip to content</a>
          <a className="nav__logo" href={home} aria-label="PlugIt home"><Plug />plugit</a>
          <div className="nav__actions">
            <a className="nav__link" href="https://github.com/swayam5342/plugit">GitHub</a>
            <a className="btn btn--primary" href={`${home}#install`}>Get PlugIt</a>
          </div>
        </div>
      </header>
      <main id="top">
        <section className="hero" data-enter aria-labelledby="nf-h">
          <div className="wrap">
            <div className="hero-text grid hero__grid">
              <div className="hero__text span-6">
                <h1 id="nf-h">Nothing plugged in here</h1>
                <p className="hero__lead">This page doesn&rsquo;t exist. The picker, the demo and the install commands are on the home page.</p>
                <div className="btn-row">
                  <a className="btn btn--primary" href={home}>Go to the home page</a>
                </div>
              </div>
              <div className="frame nf-frame span-6 start-7">
                <MissingPath />
              </div>
            </div>
          </div>
        </section>
      </main>
    </>
  );
}
