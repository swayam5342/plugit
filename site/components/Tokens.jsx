import { GITHUB } from '@/data/github';
import SectionHead from '@/components/SectionHead';

// plugit-core's own token estimate for all 1,307 GitHub tools (data/github.js), by area: each bar is the
// area's whole tool list, its lit part the reads that read-only mode offers. The four figures beside it roll once.
const AREAS = GITHUB.areas.slice(0, 10);
const MAX = AREAS[0].tokens;
const { total } = GITHUB;
const PICKED = GITHUB.tools.filter((t) => ['issues_list-for-repo', 'issues_get', 'issues_list-comments', 'pulls_list', 'pulls_get'].includes(t.name));
const PICKED_TOKENS = PICKED.reduce((s, t) => s + t.tokens, 0);
const n = (x) => x.toLocaleString('en');

export default function Tokens() {
  return (
    <section className="section" id="tokens" aria-labelledby="tokens-h">
      <div className="wrap">
        <SectionHead
          id="tokens-h"
          title={`GitHub’s whole API is ${n(total.tools)} tools`}
          lead="Every tool you offer is text the model reads before it starts. PlugIt counts each one, read-only mode drops the writes, and you keep only what the job needs."
        />
        <div className="grid grid--top">
        <dl className="stats span-6 start-7" data-moment="counter-rolls">
          <div><dt>tools in GitHub’s REST API</dt><dd className="t-stat">{n(total.tools)}</dd></div>
          <div><dt>tokens to offer every one of them</dt><dd className="t-stat">{n(total.tokens)}</dd></div>
          <div><dt>read tools left in read-only mode</dt><dd className="t-stat">{n(total.reads)}</dd></div>
          <div><dt>tokens for the five tools you pick</dt><dd className="t-stat">{n(PICKED_TOKENS)}</dd></div>
        </dl>
        <div className="panel tok-frame span-6" data-fx="silk-folds" data-fx-params='{"speed":0,"drift":0}' data-fx-seed="47">
          <div className="tui tok-chart" role="img" aria-label={`Estimated tokens for GitHub's ten largest API areas, from repos at ${n(AREAS[0].tokens)}; the read tools are the lit part of each bar`}>
            <div className="tok-head" aria-hidden="true">
              <b>api.github.com · tokens by area</b>
              <span><i className="tok-key tok-key--on" /> offered read-only <i className="tok-key" /> writes</span>
            </div>
            <div className="tok-rows" aria-hidden="true">
              {AREAS.map((a) => (
                <div key={a.tag} className="tok-row">
                  <span className="tok-name">{a.tag}</span>
                  <span className="tok-count">{a.tools}</span>
                  <span className="tok-track" style={{ '--w': `${((a.tokens / MAX) * 100).toFixed(1)}%`, '--r': `${((a.readTokens / a.tokens) * 100).toFixed(1)}%` }}><i /></span>
                  <span className="tok-val">≈{n(a.tokens)}</span>
                </div>
              ))}
            </div>
          </div>
        </div>
        </div>
      </div>
    </section>
  );
}
