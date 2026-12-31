'use client';

import { Fragment, useLayoutEffect, useRef, useState } from 'react';
import SectionHead from '@/components/SectionHead';

const DEFAULT_SPEC = 'https://raw.githubusercontent.com/github/rest-api-description/main/descriptions/api.github.com/api.github.com.json';
const DEFAULT_NAME = 'github';
const MAX_LEN = 2048;
const SKIP = new Set(['www', 'api', 'docs', 'developer', 'developers', 'raw', 'com', 'io', 'org', 'net', 'dev', 'app', 'co']);
// A local spec path: plain characters only, ending in a spec extension.
const EXT = /\.(json|ya?ml|graphqls?|gql|har)$/i;
const PATH_OK = /^[A-Za-z0-9 _.~()+\-/\\:]+$/;
// A URL ending in /graphql is a live endpoint: plugit fetches its schema by introspection.
const GQL_ENDPOINT = /\/graphql\/?$/i;

// Checks what was typed. Returns { spec } with a safe, normalised value, or { error }.
export function check(raw) {
  const s = raw.trim();
  if (!s) return { spec: '' };
  if (s.length > MAX_LEN) return { error: 'That is longer than 2,048 characters.' };
  if (/[\u0000-\u001f\u007f]/.test(s)) return { error: 'Remove the line breaks and control characters.' };

  if (/^[a-z][a-z0-9+.-]*:\/\//i.test(s)) {
    let u;
    try {
      u = new URL(s);
    } catch {
      return { error: 'That URL is not valid. Check it starts with https:// and has a host.' };
    }
    if (u.protocol !== 'https:' && u.protocol !== 'http:') return { error: 'Use an http or https URL, or a path to a spec file.' };
    if (!u.hostname || !(u.hostname.includes('.') || u.hostname === 'localhost' || u.hostname.startsWith('['))) {
      return { error: 'That URL has no proper host name.' };
    }
    if (GQL_ENDPOINT.test(u.pathname) && (u.search || u.hash)) {
      return { error: 'A GraphQL endpoint URL can’t have a ?query or #fragment: plugit refuses one.' };
    }
    if (u.username || u.password) {
      return { error: 'Leave the credentials out of the URL: plugit asks for the key separately and keeps it in your keyring.' };
    }
    // The parsed form is percent-encoded; encode quotes too so nothing breaks out of the shell quoting.
    return { spec: u.href.replace(/'/g, '%27') };
  }

  if (/^[a-z][a-z0-9+.-]*:(?![\\/])/i.test(s) && !/^[a-z]:[\\/]/i.test(s)) {
    return { error: 'Use an http or https URL, or a path to a spec file.' };
  }
  if (!EXT.test(s)) return { error: 'A spec file ends in .json, .yaml, .yml, .graphql or .har.' };
  if (!PATH_OK.test(s)) return { error: 'Use a plain file path: letters, digits, spaces and . _ - / \\ : ~ ( ) +' };
  return { spec: s };
}

// A plugit API name from a spec URL or path: lowercase letters, digits, dashes.
function nameFor(spec) {
  let words = [];
  try {
    const u = new URL(spec);
    words = u.hostname.split('.').filter((w) => !SKIP.has(w));
  } catch {
    const base = spec.split(/[\\/]/).pop() || '';
    words = [base.replace(EXT, '')];
  }
  const name = (words[0] || '').toLowerCase().replace(/[^a-z0-9-]+/g, '-').replace(/^-+|-+$/g, '').slice(0, 32);
  return name || 'my-api';
}

// Quote for a POSIX shell or PowerShell when the argument has anything special.
// check() guarantees there is no single quote left to escape.
function quote(s) {
  return /^[A-Za-z0-9_./:=?%~+-]+$/.test(s) ? s : `'${s}'`;
}

function commands(spec, name) {
  let extra = '';
  try {
    if (GQL_ENDPOINT.test(new URL(spec).pathname)) extra = ' --introspect';
  } catch { /* a file path */ }
  // A schema file names no server, so plugit needs the endpoint to pin.
  if (/\.(graphqls?|gql)$/i.test(spec)) extra = ' --endpoint https://api.example.com/graphql  # your API’s GraphQL URL';
  return `go install github.com/swayam5342/plugit/cmd/plugit@latest\nplugit add ${name} ${quote(spec)}${extra}\nplugit install ${name}`;
}

// Type the spec, read the commands. Nothing leaves the page.
export default function Install() {
  const [spec, setSpec] = useState('');
  const [error, setError] = useState('');
  const [cmd, setCmd] = useState(() => commands(DEFAULT_SPEC, DEFAULT_NAME));
  const [copied, setCopied] = useState(false);
  const field = useRef(null);

  // Grow the blank to fit what was typed, so a long URL stays readable.
  useLayoutEffect(() => {
    const el = field.current;
    if (!el) return;
    el.style.height = 'auto';
    el.style.height = `${el.scrollHeight}px`;
  }, [spec]);

  const change = (value) => {
    const v = value.replace(/[\r\n]+/g, '');
    setSpec(v);
    setError(v.trim() ? (check(v).error || '') : '');
  };

  const submit = (e) => {
    e.preventDefault();
    const r = check(spec);
    if (r.error) {
      setError(r.error);
      field.current?.focus();
      return;
    }
    setError('');
    setCmd(r.spec ? commands(r.spec, nameFor(r.spec)) : commands(DEFAULT_SPEC, DEFAULT_NAME));
    setCopied(false);
  };

  const copy = async () => {
    try {
      await navigator.clipboard.writeText(cmd);
      setCopied(true);
      setTimeout(() => setCopied(false), 1800);
    } catch {
      setCopied(false);
    }
  };

  return (
    <section className="section" id="install" aria-labelledby="install-h">
      <div className="wrap">
        <SectionHead
          id="install-h"
          title="Install PlugIt for your API"
          lead="Paste its spec URL or file path and copy three commands. Nothing leaves this page: it only fills in the commands."
        />
        <div className="grid grid--top">
          <form className="span-5 install-form" autoComplete="off" noValidate onSubmit={submit}>
            <label className="control" htmlFor="spec">
              Your API&rsquo;s spec
              <textarea
                ref={field}
                id="spec"
                name="spec"
                rows={1}
                maxLength={MAX_LEN}
                placeholder="https://… or ./openapi.yaml"
                aria-invalid={error ? 'true' : undefined}
                aria-describedby="spec-help"
                spellCheck={false}
                value={spec}
                onChange={(e) => change(e.target.value)}
                onKeyDown={(e) => { if (e.key === 'Enter') submit(e); }}
              />
            </label>
            <p id="spec-help" className={`install-help${error ? ' is-error' : ''}`} aria-live="polite">
              {error || 'An https URL or GraphQL endpoint, or a path to a .json, .yaml, .graphql or .har file. Empty, it uses GitHub’s.'}
            </p>
            <button className="btn btn--primary" type="submit">Get my commands</button>
            <p className="install__note">
              Any recent Go works, on Windows, macOS or Linux. No Go? <a className="link" href="https://github.com/swayam5342/plugit/releases">Download a release binary</a>.
            </p>
            <p className="install__note">
              Have Docker? Try a spec without installing: <code>docker run -i <span className="nowrap">--rm</span> ghcr.io/swayam5342/plugit run <span className="nowrap">&lt;spec-url&gt;</span></code>. <a className="link" href="https://github.com/swayam5342/plugit#run-it-with-docker">Set it up in your client</a>.
            </p>
          </form>
          <div className="panel install-panel span-6 start-7">
            <div className="tui commands">
              <div className="tui-head">
                <span className="tui-dim">terminal</span>
                <button className="commands__copy" type="button" onClick={copy}>{copied ? 'Copied' : 'Copy the commands'}</button>
              </div>
              {/* a long URL breaks only after a slash, never inside a word */}
              <pre><code aria-live="polite">{cmd.split('/').map((part, i) => <Fragment key={i}>{i > 0 && <>/<wbr /></>}{part}</Fragment>)}</code></pre>
            </div>
          </div>
        </div>
      </div>
    </section>
  );
}
