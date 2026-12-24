'use client';

import { useEffect, useRef, useState } from 'react';
import { asset } from '@/lib';
import SectionHead from '@/components/SectionHead';

// The real vhs recording (48 s), with its moments as chapters that seek the video.
const CHAPTERS = [
  { at: 3.9, still: 'still-picker.jpg', label: 'Pick the tools' },
  { at: 9.0, still: 'still-detail.jpg', label: 'Inspect a tool' },
  { at: 22.2, still: 'still-try.jpg', label: 'Make a real call' },
  // a plain terminal tile for these two: their frames show the recording machine's local paths
  { at: 26.9, still: 'chapter-terminal.svg', label: 'Choose a client' },
  { at: 30.6, still: 'chapter-terminal.svg', label: 'Install it' },
  { at: 37.2, still: 'still-graphql.jpg', label: 'A GraphQL schema' },
  { at: 41.8, still: 'still-har.jpg', label: 'A HAR capture' },
];

const clock = (s) => `0:${String(Math.floor(s)).padStart(2, '0')}`;

// It plays only when asked: a click on the video or on a chapter.
export default function Film() {
  const video = useRef(null);
  const [current, setCurrent] = useState(-1);

  useEffect(() => {
    const v = video.current;
    if (!v) return undefined;
    const onTime = () => {
      let idx = -1;
      CHAPTERS.forEach((c, i) => { if (v.currentTime >= c.at - 0.3) idx = i; });
      setCurrent(idx);
    };
    v.addEventListener('timeupdate', onTime);
    return () => v.removeEventListener('timeupdate', onTime);
  }, []);

  const seek = (at) => {
    const v = video.current;
    if (!v) return;
    v.currentTime = at;
    v.play().catch(() => {});
  };

  return (
    <section className="section" id="demo" aria-labelledby="demo-h">
      <div className="wrap">
        <SectionHead
          id="demo-h"
          title="PlugIt in a real terminal, 48 seconds"
          lead="This recording uses the Petstore sample API: add it, inspect a tool, keep three response fields, make one call and install it into Claude Desktop. Then a GraphQL schema and a browser capture."
        />
        <div className="player fill">
          <div className="player__screen">
            <video
              ref={video}
              src={asset('/media/demo.mp4')}
              poster={asset('/media/demo-poster.jpg')}
              width={1280}
              height={760}
              controls
              muted
              playsInline
              preload="metadata"
              aria-label="Screen recording of PlugIt in a terminal"
            />
          </div>
          <ol className="player__list" aria-label="Chapters">
            {CHAPTERS.map((c, i) => (
              <li key={c.at}>
                <button type="button" className="chapter" onClick={() => seek(c.at)} aria-current={current === i ? 'true' : undefined}>
                  <img src={asset(`/media/${c.still}`)} width={1280} height={760} alt="" loading="lazy" />
                  <span>{c.label}<small>{clock(c.at)}</small></span>
                </button>
              </li>
            ))}
          </ol>
        </div>
      </div>
    </section>
  );
}
