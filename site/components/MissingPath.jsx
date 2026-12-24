'use client';

import { useEffect, useState } from 'react';
import { STAR } from '@/components/glyphs';

// The 404 page's terminal: the picker's own empty state, filtered by the path that was asked for.
export default function MissingPath() {
  const [path, setPath] = useState('this-page');
  useEffect(() => { setPath(decodeURIComponent(window.location.pathname).replace(/^\/+/, '').slice(0, 60) || 'this-page'); }, []);
  return (
    <div className="tui" role="img" aria-label="The PlugIt picker: no tool matches this path">
      <div className="tui-box" aria-hidden="true"><span className="tui-accent">{STAR}</span> <b>plugit</b> <span className="tui-dim">·</span> <b>plugit.swayam.li</b></div>
      <div className="tui-dim" aria-hidden="true">no tool matches /{path}</div>
      <div className="tui-box tui-prompt" aria-hidden="true"><span className="tui-accent">&gt; /</span> {path}</div>
    </div>
  );
}
