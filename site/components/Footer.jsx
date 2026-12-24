import Plug from '@/components/Plug';

const REPO = 'https://github.com/swayam5342/plugit';

// The columns follow the nav: the product's sections, then the project's own pages.
const COLUMNS = [
  ['Product', [['Demo', '#demo'], ['How it works', '#how'], ['Install', '#install']]],
  ['Safety', [['Guards', '#safety'], ['Tokens', '#tokens']]],
  ['Clients', [['Clients and formats', '#clients'], ['Questions', '#faq']]],
  ['Project', [['GitHub', REPO], ['Releases', `${REPO}/releases`], ['Go library docs', 'https://core.plugit.swayam.li/'], ['Security policy', `${REPO}/blob/main/SECURITY.md`]]],
];

// footer.closing: the close and the links in one last screen.
export default function Footer() {
  return (
    <footer className="footer closing" id="contact" aria-labelledby="close-h">
      <div className="wrap">
        <div className="closing__cta close--type">
          <div className="section-head">
            <h2 id="close-h">Serve your first API to Claude today</h2>
            <p className="t-lead">Free and open source under the Apache-2.0 licence.</p>
          </div>
          <a className="btn btn--primary btn--xl" href="#install">
            Get PlugIt
            <svg className="m-arrow" viewBox="0 0 12 12" aria-hidden="true"><path className="m-arrow__stem" d="M1 6h8" /><path className="m-arrow__head" d="M4.5 2.5 8 6l-3.5 3.5" /></svg>
          </a>
        </div>
        <div className="closing__links">
          <div className="grid">
            <div className="span-4 stack-4">
              <a className="nav__logo" href="#top"><Plug />plugit</a>
              <p className="footer__lede">One local binary, no account.</p>
            </div>
            {COLUMNS.map(([head, links]) => (
              <div key={head} className="span-2 footer__col">
                <h3>{head}</h3>
                <ul>
                  {links.map(([label, href]) => <li key={label}><a href={href}>{label}</a></li>)}
                </ul>
              </div>
            ))}
          </div>
          <div className="footer__legal">
            <span>&copy; 2026 PlugIt · <a href={`${REPO}/blob/main/LICENSE`}>Apache-2.0</a></span>
            <span>Product names and logos are trademarks of their owners.</span>
          </div>
        </div>
      </div>
    </footer>
  );
}
