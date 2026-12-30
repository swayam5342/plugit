'use client';

import { useEffect, useRef, useState } from 'react';
import { asset } from '@/lib';
import SectionHead from '@/components/SectionHead';

// Six clips cut from the real vhs recording (demo/demo.tape, the Petstore sample API), shown one at a time.
// 27-34 s (choosing a client, installing) is left out: those frames show the recording machine's local paths.
// Each clip, from demo.mp4, and its length in seconds (the carousel moves on when it ends):
//   ffmpeg -ss FROM -to TO -i demo.mp4 -vf "fps=10,scale=960:-1:flags=lanczos,split[a][b];[a]palettegen=max_colors=64:stats_mode=full[p];[b][p]paletteuse=dither=none" -loop 0 demo-N.gif
const CLIPS = [
  ['1-pick', 'Add a spec, pick the tools', 'plugit add reads the Petstore spec and opens the picker; reads are offered, writes are not', 9],
  ['2-inspect', 'Inspect a tool', "one tool's parameters, token cost, lint and input schema", 3.5],
  ['3-fields', 'Keep three response fields', 'response fields set to id, name and status', 4],
  ['4-call', 'Save, lint and make a real call', 'plugit lint warns about a password parameter, then plugit try returns two pets with only the three fields', 8.9],
  ['5-graphql', 'Add a GraphQL schema', 'plugit add with a GraphQL schema file and its endpoint opens the same picker', 7.6],
  ['6-har', 'Add a HAR capture', 'plugit add with a browser capture lists the hosts it saw and asks which API to pin', 6.4],
];

export default function Film() {
  const [at, setAt] = useState(0);
  const [play, setPlay] = useState(0); // counts each time a clip comes up
  // a browser runs one timeline per GIF address, so a clip shown again would carry on mid-loop: each GIF is fetched
  // once and every later showing gets a blob: address of its own, which starts on the first frame
  const blobs = useRef(new Map());
  const [src, setSrc] = useState(() => asset(`/media/demo-${CLIPS[0][0]}.gif`));
  const [held, setHeld] = useState(false); // the pointer or keyboard focus is on the carousel
  const [still, setStill] = useState(false); // reduced motion: no auto-advance, and the stills stand in
  const [seen, setSeen] = useState(false); // it advances only while on screen
  const root = useRef(null);

  const go = (n) => { setAt((n + CLIPS.length) % CLIPS.length); setPlay((p) => p + 1); };

  useEffect(() => {
    const mq = window.matchMedia('(prefers-reduced-motion: reduce)');
    const on = () => setStill(mq.matches);
    on();
    mq.addEventListener('change', on);
    const io = new IntersectionObserver(([e]) => setSeen(e.isIntersecting), { threshold: 0.5 });
    io.observe(root.current);
    return () => { mq.removeEventListener('change', on); io.disconnect(); };
  }, []);

  useEffect(() => {
    if (held || still || !seen) return undefined;
    const t = setTimeout(() => go(at + 1), CLIPS[at][3] * 1000 + 800);
    return () => clearTimeout(t);
  }, [at, play, held, still, seen]);

  useEffect(() => {
    const gif = asset(`/media/demo-${CLIPS[at][0]}.gif`);
    const blob = blobs.current.get(gif);
    if (!blob) {
      setSrc(gif); // a first showing is a first load: it starts on frame one
      fetch(gif).then((r) => (r.ok ? r.blob() : null)).then((b) => b && blobs.current.set(gif, b)).catch(() => {});
      return undefined;
    }
    const url = URL.createObjectURL(blob);
    setSrc(url);
    return () => URL.revokeObjectURL(url);
  }, [at, play]);

  const [file, title, alt] = CLIPS[at];
  return (
    <section className="section" id="demo" aria-labelledby="demo-h">
      <div className="wrap">
        <SectionHead
          id="demo-h"
          title="PlugIt in a real terminal"
          lead="Six moments from one recording with the Petstore sample API: add it, pick and inspect a tool, keep three fields, make a real call. Then a GraphQL schema and a browser capture."
        />
        <div
          ref={root}
          className="grid carousel"
          role="region"
          aria-roledescription="carousel"
          aria-label="PlugIt demo clips"
          onMouseEnter={() => setHeld(true)}
          onMouseLeave={() => setHeld(false)}
          onFocus={() => setHeld(true)}
          onBlur={(e) => { if (!e.currentTarget.contains(e.relatedTarget)) setHeld(false); }}
        >
          <ol className="carousel__list span-5">
            {CLIPS.map(([f, t], n) => (
              <li key={f}>
                <button type="button" className="carousel__item" aria-current={n === at ? 'true' : undefined} onClick={() => go(n)}>
                  <span className="carousel__num" aria-hidden="true">{n + 1}</span>{t}
                </button>
              </li>
            ))}
          </ol>
          <div className="carousel__stage span-7 start-6">
            <div className="panel panel--flush clip-panel" aria-live={held || still ? 'polite' : 'off'}>
              <picture key={src}>
                <source media="(prefers-reduced-motion: reduce)" srcSet={asset(`/media/demo-${file}.jpg`)} />
                <img src={src} width={960} height={570} alt={`Terminal recording: ${alt}`} />
              </picture>
            </div>
            <div className="carousel__bar">
              <span className="carousel__count">{at + 1} / {CLIPS.length} · {title}</span>
              <span className="carousel__arrows">
                <button type="button" className="carousel__arrow" aria-label="Previous clip" onClick={() => go(at - 1)}>
                  <svg viewBox="0 0 12 12" aria-hidden="true"><path d="M7.5 2.5 4 6l3.5 3.5" /></svg>
                </button>
                <button type="button" className="carousel__arrow" aria-label="Next clip" onClick={() => go(at + 1)}>
                  <svg viewBox="0 0 12 12" aria-hidden="true"><path d="M4.5 2.5 8 6l-3.5 3.5" /></svg>
                </button>
              </span>
            </div>
          </div>
        </div>
      </div>
    </section>
  );
}
