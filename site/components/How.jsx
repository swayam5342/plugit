import { PROMPT } from '@/components/glyphs';
import SectionHead from '@/components/SectionHead';

// silk-folds held still, a new seed per panel; it takes the page's dark ground (site.css --ground-*)
const GROUND = { 'data-fx': 'silk-folds', 'data-fx-params': '{"speed":0,"drift":0}' };

// Three commands on GitHub's API, each card showing what that command prints (internal/cli add_summary.go,
// try.go, install.go). The five picked tools and their ≈1.9k tokens are plugit-core's own figures (data/github.js).
const STEPS = [
  {
    title: 'Add the spec',
    text: 'PlugIt parses GitHub’s 1,307 operations in a sandboxed child process, pins the base URL and opens the picker.',
    label: 'plugit add saving five GitHub tools, about 1.9k tokens, with the base URL pinned',
    body: (
      <>
        <div><span className="tui-accent">{PROMPT}</span> plugit add github api.github.com.json</div>
        <div className="tui-dim">… pick five tools; s saves …</div>
        <div>Saved github: 5 tools, ≈1.9k tokens,</div>
        <div>base URL https://api.github.com.</div>
        <div> </div>
        <div>Next:</div>
        <div>  plugit auth github</div>
        <div>  plugit install github</div>
        <div>  plugit try github &lt;tool&gt;</div>
      </>
    ),
  },
  {
    title: 'Try a tool',
    text: 'One real call from your terminal. The token is masked in the request and in anything GitHub sends back.',
    label: 'plugit try listing the issues of octocat/Hello-World with the token masked',
    body: (
      <>
        <div><span className="tui-accent">{PROMPT}</span> plugit try github issues_list-for-repo</div>
        <div>    --arg owner=octocat --arg repo=Hello-World</div>
        <div><span className="tui-dim">→</span> GET https://api.github.com/repos/</div>
        <div>    octocat/Hello-World/issues</div>
        <div>  Accept: application/json, */*;q=0.8</div>
        <div>  Authorization: <span className="tui-accent">***</span></div>
        <div>  User-Agent: plugit/0.3.0</div>
        <div><span className="tui-dim">←</span></div>
        <div><span className="tui-ok">HTTP 200 OK</span> application/json</div>
        <div className="tui-dim">Filtered to fields: number, title, state</div>
        <div>[{'{'}&quot;number&quot;: 1347, &quot;state&quot;: &quot;open&quot;,</div>
        <div>  &quot;title&quot;: &quot;Found a bug&quot;{'}'}]</div>
      </>
    ),
  },
  {
    title: 'Install the client',
    text: 'You see the diff and say yes. The old config is backed up, and the entry holds no secret.',
    label: 'plugit install adding the github entry to Claude Desktop after a backup',
    body: (
      <>
        <div><span className="tui-accent">{PROMPT}</span> plugit install github</div>
        <div className="tui-dim">… choose Claude Desktop …</div>
        <div className="tui-add">+   &quot;github&quot;: {'{'}</div>
        <div className="tui-add">+     &quot;command&quot;: &quot;/home/you/go/bin/plugit&quot;,</div>
        <div className="tui-add">+     &quot;args&quot;: <span>[</span>&quot;serve&quot;, &quot;github&quot;]</div>
        <div className="tui-add">+   {'}'}</div>
        <div>Write this change? <span className="tui-accent">y</span></div>
        <div>Backed up the previous config to</div>
        <div className="tui-dim">  …json.plugit-backup-20261224T104200</div>
        <div>Updated …/claude_desktop_config.json.</div>
        <div>Restart Claude Desktop to pick up the change.</div>
      </>
    ),
  },
];

export default function How() {
  return (
    <section className="section" id="how" aria-labelledby="how-h">
      <div className="wrap">
        <SectionHead
          id="how-h"
          title="From GitHub’s spec to a Claude tool in 3 commands"
          lead="Add the spec, make one call from your terminal, then install the server into your client. Each card shows what the command prints."
        />
        <div className="grid">
          {STEPS.map((s, i) => (
            <article key={s.title} className="card card--row m-nolift span-4">
              <span className="step-num" aria-hidden="true">{i + 1}</span>
              <h3>{s.title}</h3>
              <p>{s.text}</p>
              <div className="panel panel--flush how-panel" {...GROUND} data-fx-seed={String(21 + i * 17)} role="img" aria-label={s.label}>
                <div className="tui how-tui" aria-hidden="true">{s.body}</div>
              </div>
            </article>
          ))}
        </div>
      </div>
    </section>
  );
}
