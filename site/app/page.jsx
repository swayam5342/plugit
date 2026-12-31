import Picker from '@/components/Picker';
import Film from '@/components/Film';
import How from '@/components/How';
import Safety from '@/components/Safety';
import Tokens from '@/components/Tokens';
import Clients from '@/components/Clients';
import Install from '@/components/Install';
import Footer from '@/components/Footer';
import Plug from '@/components/Plug';
import SectionHead from '@/components/SectionHead';
import { asset } from '@/lib';

/* type: software (a developer tool)
   deal: hero collage, nav-cards, footer-columns, buttons solid, the client's own plug mark.
   One dark ground for the whole page at the owner's ask (no light band, no sand panels: site.css
   --ground-*), one accent, one section head (SectionHead). Nothing loops, so no pause buttons: the hero
   frame is a still ground, the How grounds are silk-folds drawn once, the diagram pulses one cycle.
   moments: liquid-type in #local (the one promise a visitor should keep), counter-rolls in #tokens
   (GitHub's real figures from plugit-core, data/github.js, arrive once) */

const ARROW = (
  <svg className="m-arrow" viewBox="0 0 12 12" aria-hidden="true"><path className="m-arrow__stem" d="M1 6h8" /><path className="m-arrow__head" d="M4.5 2.5 8 6l-3.5 3.5" /></svg>
);
const CHEV = (
  <svg className="chev" viewBox="0 0 12 12" aria-hidden="true"><path d="M3 4.5l3 3 3-3" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" /></svg>
);

const MENU = [
  ['#how', 'still-picker.jpg', 'Tool picker', 'Choose tools and see what each costs in tokens', 'The PlugIt tool picker in a terminal'],
  ['#safety', 'still-try.jpg', 'Safety guards', 'Read-only mode, masked keys, a pinned host, lint', 'plugit try calling one tool, its key masked'],
  ['#clients', 'still-graphql.jpg', 'GraphQL and HAR', 'The same picker for schemas and browser captures', 'The PlugIt picker holding a GraphQL schema'],
];

const FAQ = [
  ['Does PlugIt send my data anywhere?', 'No. No account, no telemetry; calls go only to the host you pinned.'],
  ['Can the model change data through PlugIt?', 'Not in read-only mode. Confirm-writes asks you before each write; full does not ask.'],
  ['Where does PlugIt keep my API keys?', 'In your OS keyring or an environment variable, never in its config or on the command line.'],
  ['Does PlugIt need Go installed?', 'No. Release binaries cover Windows, macOS and Linux; any recent Go can go install it. There is a Docker image for plugit run too.'],
  ['Does PlugIt read gRPC?', 'Not yet: it is designed but not built. Today PlugIt reads REST and GraphQL.'],
];

function Nav() {
  return (
    <header className="nav">
      <div className="wrap nav__bar">
        <a className="skip-link" href="#top">Skip to content</a>
        <a className="nav__logo" href="#top" aria-label="PlugIt, back to the top"><Plug />plugit</a>
        <nav className="nav__links" aria-label="Main">
          <div className="nav__item">
            <a className="nav__link" href="#how">Product {CHEV}</a>
            <div className="nav__menu">
              <div className="wrap grid">
                {MENU.map(([href, still, title, line, alt]) => (
                  <a key={title} className="menu-card span-4" href={href}>
                    <div className="panel"><img className="frame__img" src={asset(`/media/${still}`)} width={1280} height={760} alt={alt} loading="lazy" /></div>
                    <span className="t-card">{title}</span>
                    <span className="t-small muted">{line}</span>
                  </a>
                ))}
              </div>
            </div>
          </div>
          <div className="nav__item"><a className="nav__link" href="#demo">Demo</a></div>
          <div className="nav__item"><a className="nav__link" href="#safety">Safety</a></div>
          <div className="nav__item"><a className="nav__link" href="#clients">Clients</a></div>
          <div className="nav__item"><a className="nav__link" href="#faq">Questions</a></div>
        </nav>
        <div className="nav__actions">
          <a className="nav__link" href="https://github.com/swayam5342/plugit">GitHub</a>
          <a className="btn btn--primary" href="#install">Get PlugIt</a>
        </div>
        <button className="nav__toggle" type="button" aria-expanded="false" aria-label="Menu">
          <svg width="18" height="18" viewBox="0 0 18 18" aria-hidden="true"><path d="M2 5h14M2 13h14" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" /></svg>
        </button>
      </div>
    </header>
  );
}

function Hero() {
  return (
    <section className="hero hero--collage" data-enter aria-labelledby="hero-h">
      <div className="wrap">
        <div className="hero-text grid hero__grid">
          <div className="hero__text span-5">
            <h1 id="hero-h">MCP servers for any REST or GraphQL API</h1>
            <p className="hero__lead">
              Point PlugIt at an OpenAPI spec, a Postman collection, a GraphQL schema or a HAR capture. Pick the tools in
              your terminal, and Claude, Cursor or VS Code can call them.
            </p>
            <div className="btn-row">
              <a className="btn btn--primary" href="#install">Get PlugIt{ARROW}</a>
              <a className="btn btn--secondary" href="#demo">Watch the demo</a>
            </div>
            <p className="hero__proof">v0.3.3 · one Go binary for Windows, macOS and Linux · Apache-2.0</p>
          </div>
          <div className="hero__art span-6 start-7">
            <div className="ly-piece ly-piece--main">
              <Picker />
            </div>
          </div>
        </div>
      </div>
    </section>
  );
}

// The one promise to keep: the token goes into the OS keyring (plugit auth's own lines, internal/cli/auth.go),
// and the client's config gets only the command that starts PlugIt (internal/cli/install.go's entry).
function Statement() {
  return (
    <section className="section statement" id="local" aria-labelledby="local-h">
      <div className="wrap">
        <div className="grid sec-head">
          <div className="span-5" data-moment="liquid-type">
            <h2 id="local-h" className="mo-lt__type">PlugIt keeps your keys in your keyring</h2>
          </div>
          <p className="span-6 start-7 t-lead">
            PlugIt runs on your machine: no account, no hosted backend, no LLM calls, no telemetry. A client&rsquo;s config
            gets the command that starts PlugIt, never the secret.
          </p>
        </div>
        <div className="grid fill">
          <div className="frame frame--fill key-frame span-6">
            <div className="tui" role="img" aria-label="plugit auth github storing the token in the OS keyring item plugit/api-github, the input hidden">
              <div aria-hidden="true"><span className="tui-accent">&gt;</span> plugit auth github</div>
              <div aria-hidden="true">Credential for github (input hidden): <span className="tui-dim">········</span></div>
              <div aria-hidden="true"><span className="tui-ok">Stored the credential for github in keyring:plugit/api-github.</span></div>
              <div aria-hidden="true">Saved auth to github&rsquo;s plugit.yaml. Reconnect your MCP client to use it.</div>
            </div>
          </div>
          <div className="frame frame--fill key-frame span-6">
            <div className="tui" role="img" aria-label="Claude Desktop's config entry for github: the command plugit serve github, with no token in it">
              <div className="tui-dim" aria-hidden="true">claude_desktop_config.json</div>
              <div aria-hidden="true">&quot;github&quot;: {'{'}</div>
              <div aria-hidden="true">  &quot;command&quot;: &quot;/home/you/go/bin/plugit&quot;,</div>
              <div aria-hidden="true">  &quot;args&quot;: <span>[</span>&quot;serve&quot;, &quot;github&quot;]</div>
              <div aria-hidden="true">{'}'}</div>
              <div className="tui-ok" aria-hidden="true">✓ no token, no env value: only the command</div>
            </div>
          </div>
        </div>
      </div>
    </section>
  );
}

// six of plugit --help's commands, each with its own description from the help text
const HELP = [
  ['add', 'Save an API: fetch its spec, pin the base URL, pick tools'],
  ['try', 'Call one tool once and print the request and response (secrets redacted)'],
  ['install', "Add a saved API to an MCP client's config (shows a diff, backs up, asks first)"],
  ['run', 'Serve a spec as MCP tools on stdio, with no setup (read-only by default)'],
  ['doctor', 'Check saved APIs, credentials and client installs; report relaxed security defaults'],
  ['logs', 'Show recorded tool calls (live inspector on a terminal)'],
];

function Faq() {
  return (
    <section className="section" id="faq" aria-labelledby="faq-h">
      <div className="wrap">
        <SectionHead id="faq-h" title="Questions about PlugIt" lead="Something else? Ask on GitHub, where the code and the issues are." />
        <div className="grid grid--top">
          <div className="span-5 faq-side">
            <div className="frame faq-frame">
              <div className="tui" role="img" aria-label="plugit --help listing add, try, install, run, doctor and logs">
                <div aria-hidden="true"><span className="tui-accent">&gt;</span> plugit --help</div>
                <div className="tui-dim" aria-hidden="true">Turn any REST API into a curated, safe MCP server</div>
                {HELP.map(([c, d]) => (
                  <div key={c} className="help-row" aria-hidden="true"><b>{c}</b><span className="tui-dim">{d}</span></div>
                ))}
              </div>
            </div>
            <p><a className="link" href="https://github.com/swayam5342/plugit/issues">Open an issue</a></p>
          </div>
          <div className="faq span-6 start-7">
            {FAQ.map(([q, a]) => (
              <div key={q} className="faq__item"><h3>{q}</h3><p>{a}</p></div>
            ))}
          </div>
        </div>
      </div>
    </section>
  );
}

export default function Home() {
  return (
    <>
      <Nav />
      <main id="top">
        <Hero />
        <Film />
        <How />
        <Statement />
        <Safety />
        <Tokens />
        <Clients />
        <Install />
        <Faq />
      </main>
      <Footer />
    </>
  );
}
