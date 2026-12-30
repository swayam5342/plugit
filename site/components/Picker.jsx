'use client';

import { STAR } from '@/components/glyphs';
import { useMemo, useState } from 'react';
import { GITHUB } from '@/data/github';

const METHOD_ORDER = ['GET', 'HEAD', 'OPTIONS', 'POST', 'PUT', 'PATCH', 'DELETE'];
const MODES = ['read-only', 'confirm-writes', 'full'];
const BUDGET = 8000; // the picker's large-toolset threshold (lint L010)

// Same rule as policy.Lists: read-only offers only read tools; the other
// modes offer everything (confirm-writes asks first).
const offered = (t, mode) => mode !== 'read-only' || t.safety === 'read-only';

function groups(tools) {
  const by = new Map();
  for (const t of tools) {
    const g = t.tag || '(untagged)';
    if (!by.has(g)) by.set(g, []);
    by.get(g).push(t);
  }
  for (const list of by.values()) {
    list.sort((a, b) => a.path.localeCompare(b.path) || METHOD_ORDER.indexOf(a.method) - METHOD_ORDER.indexOf(b.method));
  }
  return [...by.entries()].sort(([a], [b]) => a.localeCompare(b));
}

// tokens.Format in plugit-core: ≈656, ≈1.9k, ≈32k
function formatTokens(n) {
  if (n < 1000) return `≈${n}`;
  if (n < 9950) return `≈${(n / 1000).toFixed(1)}k`;
  return `≈${Math.round(n / 1000)}k`;
}

// Five tools already picked, as after a few presses of space (plugit add itself starts a spec this big empty).
const PICKED = ['issues_list-for-repo', 'issues_get', 'issues_list-comments', 'pulls_list', 'pulls_get'];
const TOOLS = GITHUB.tools;

// The PlugIt picker with GitHub's real issues and pulls tools (SPEC §2.3): toggle tools
// and the policy mode, and the budget updates exactly as in the terminal.
// The status line sits under the header here (the terminal shows it at the
// foot), so the hero frame's cut never hides it.
export default function Picker() {
  // the picker's / filter, as in the terminal: name or path, any case; it starts on "comment" so the
  // window holds a screen of rows, and clearing it lists all 107
  const [filter, setFilter] = useState('comment');
  const grouped = useMemo(() => {
    const f = filter.trim().toLowerCase();
    return groups(f ? TOOLS.filter((t) => `${t.name} ${t.path}`.toLowerCase().includes(f)) : TOOLS);
  }, [filter]);
  const [mode, setMode] = useState('read-only');
  const [selected, setSelected] = useState(() => new Set(TOOLS.filter((t) => PICKED.includes(t.name)).map((t) => t.key)));
  const [cursor, setCursor] = useState('GET /repos/{owner}/{repo}/issues/{issue_number}/comments');
  const [dirty, setDirty] = useState(false);

  const toggle = (key) => {
    setSelected((s) => {
      const n = new Set(s);
      n.has(key) ? n.delete(key) : n.add(key);
      return n;
    });
    setCursor(key);
    setDirty(true);
  };
  const toggleGroup = (list) => {
    setSelected((s) => {
      const n = new Set(s);
      const all = list.every((t) => n.has(t.key));
      for (const t of list) all ? n.delete(t.key) : n.add(t.key);
      return n;
    });
    setDirty(true);
  };

  const picked = TOOLS.filter((t) => selected.has(t.key));
  const live = picked.filter((t) => offered(t, mode));
  const budget = live.reduce((sum, t) => sum + t.tokens, 0);
  const writes = picked.filter((t) => t.safety !== 'read-only').length;
  const notOffered = picked.length - live.length;
  const current = TOOLS.find((t) => t.key === cursor) || TOOLS[0];
  const gaugeColor = budget > BUDGET ? 'var(--tui-err)' : budget * 3 > BUDGET * 2 ? 'var(--tui-warn)' : 'var(--tui-ok)';

  let stats = `${picked.length} ${picked.length === 1 ? 'tool' : 'tools'} · ${formatTokens(budget)} tokens · ${writes} write`;
  if (notOffered > 0) stats += ` · ${notOffered} not offered`;

  return (
    <div className="tui picker" data-mode={mode} role="group" aria-label="PlugIt's tool picker with GitHub's issues and pulls tools. Toggle tools and the policy mode.">
      <div className="tui-box">
        <div className="tui-head">
          <span>
            <span className="tui-accent">{STAR}</span> <b>plugit</b> <span className="tui-dim">·</span> <b>github</b>{' '}
            {dirty && <span className="tui-warn">● unsaved</span>}
          </span>
          <button
            className="tui-pill"
            type="button"
            aria-label={`${mode}: the policy mode. Press to change it.`}
            onClick={() => setMode((m) => MODES[(MODES.indexOf(m) + 1) % MODES.length])}
          >
            {mode}
          </button>
        </div>
        <div className="tui-dim">Pick the tools to expose · {TOOLS.length} of {GITHUB.total.tools.toLocaleString('en')} operations</div>
      </div>

      <div className="tui-status" aria-live="polite">
        <span className="tui-stats">{stats}</span>
        <span className="tui-gauge" aria-hidden="true">
          <i style={{ width: `${Math.max(Math.min((budget / BUDGET) * 100, 100), budget ? 1 : 0)}%`, background: gaugeColor }} />
        </span>
      </div>

      <div className="tui-list" role="group" aria-label="GitHub issues and pulls operations">
        {grouped.map(([name, list]) => (
          <div key={name} role="presentation">
            <button type="button" className="g-row" onClick={() => toggleGroup(list)} aria-label={`${name} ${list.filter((t) => selected.has(t.key)).length}/${list.length}: toggle every tool in ${name}`}>
              <span className="tui-dim" aria-hidden="true">▾</span> <b className="tui-accent">{name}</b>{' '}
              <span className="tui-ok">{list.filter((t) => selected.has(t.key)).length}/{list.length}</span>
            </button>
            {list.map((t) => {
              const on = selected.has(t.key);
              const isOffered = offered(t, mode);
              let extra = isOffered ? (on ? formatTokens(t.tokens) : '') : 'not offered';
              if (isOffered && mode === 'confirm-writes' && t.safety !== 'read-only') extra = on ? `${formatTokens(t.tokens)} ask` : 'ask';
              return (
                <button
                  key={t.key}
                  type="button"
                  role="checkbox"
                  aria-checked={on}
                  className={`t-row${isOffered ? '' : ' off'}${cursor === t.key ? ' is-cursor' : ''}`}
                  onClick={() => toggle(t.key)}
                  onFocus={() => setCursor(t.key)}
                  onMouseEnter={() => setCursor(t.key)}
                >
                  <span className="dot">{on ? '●' : '○'}</span>
                  <span className={`m ${t.method.toLowerCase()}`}>{t.method}</span>
                  <span className="n">{t.name}</span>
                  <span className="x">{extra}</span>
                </button>
              );
            })}
          </div>
        ))}
        {grouped.length === 0 && <div className="tui-dim tui-empty">no tool matches /{filter}</div>}
      </div>
      {/* under the list, not over it: a description that wraps to more lines must never move the rows
          under the pointer, or hovering flips between two rows */}
      <div className="tui-detail">
        <span className="tui-dim">⎿</span>{'  '}
        <span className={`m ${current.method.toLowerCase()}`}>{current.method}</span> {current.path}
        <span className="tui-dim tui-desc">{current.desc}</span>
      </div>

      <label className="tui-box tui-prompt">
        <span className="tui-accent">&gt; /</span>
        <input
          className="tui-filter"
          type="text"
          value={filter}
          onChange={(e) => setFilter(e.target.value.slice(0, 40))}
          aria-label="Filter the tools by name or path"
          spellCheck={false}
          autoComplete="off"
        />
        <span className="tui-dim tui-keys">space toggle · m mode · s save</span>
      </label>
    </div>
  );
}
