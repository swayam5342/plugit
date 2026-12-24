import Script from 'next/script';
import { Geist, Geist_Mono } from 'next/font/google';
import { asset, SITE_URL } from '../lib';

// tasteskill deal (plan line 2): palette blue-black-cornflower, Geist + Geist Mono, radius sharp,
// buttons solid, one dark ground (data-ground sky, recoloured in site.css), hero collage on a still gradient, card grounds silk-folds,
// moments liquid-type (#local) and counter-rolls (#tokens). The :root block is as start.mjs printed it, --p-muted lifted for contrast.
// next/font serves both faces from the site itself: subset woff2, preloaded, and no request to Google.
const geist = Geist({ subsets: ['latin'], variable: '--font-geist', display: 'swap' });
const geistMono = Geist_Mono({ subsets: ['latin'], weight: ['400', '500'], variable: '--font-geist-mono', display: 'swap' });

const ROOT = `:root {
  --p-bg: #0a0d14; --p-surface: #131824; --p-ink: #e9edf3; --p-muted: #a6aebb;
  --p-accent: #5ab9fc; --p-accent-ink: #0a0d14; --p-action: #5ab9fc; --p-action-ink: #0a0d14;
  --p-inv-bg: #e9edf3; --p-inv-surface: #d7dbe1; --p-inv-ink: #0a0d14; --p-inv-muted: #54575f;
  --p-inv-accent: #0a0d14; --p-inv-accent-ink: #e9edf3; --p-inv-action: #0a0d14; --p-inv-action-ink: #e9edf3;
  --font-display: var(--font-geist), system-ui, sans-serif;
  --font-text: var(--font-geist), system-ui, sans-serif;
  --font-mono: var(--font-geist-mono), ui-monospace, "SFMono-Regular", Menlo, Consolas, monospace;
  --display-weight: 500;
  --display-tracking: -0.035em;
  --display-tracking-xl: -0.045em;
}`;

// The kit's order matters: system, cards, motion, layout, icons; then the palette; then the rest.
const KIT_CSS = ['system.css', 'ui/cards.css', 'motion/motion.css', 'layout/layout.css', 'icons/icon.css'];
const LATE_CSS = ['/assets/ui/base.css', '/assets/diagrams/diagram.css', '/site.css'];
const MOMENTS = ['moments/moments.js', 'moments/lib.js', 'moments/liquid-type/moment.js', 'moments/counter-rolls/moment.js'];
// system.js mounts the moments, grounds and tabs; motion.js the hover layer and the hero's entrance;
// layout.js the hero's own parts; mount.js the diagram. They run after React has hydrated the page.
const MODULES = ['system.js', 'motion/motion.js', 'layout/layout.js', 'diagrams/mount.js'];

const TITLE = 'PlugIt: MCP servers for any REST or GraphQL API';
const DESCRIPTION =
  'One local Go binary that turns an OpenAPI spec, Postman collection, GraphQL schema or HAR capture into MCP tools for Claude, Cursor and VS Code.';

export const metadata = {
  metadataBase: new URL(SITE_URL),
  title: TITLE,
  description: DESCRIPTION,
  alternates: { canonical: asset('/') },
  openGraph: {
    type: 'website',
    title: TITLE,
    description: 'Pick the tools in your terminal; PlugIt keeps your keys in the keyring and the model read-only until you say so.',
    images: [asset('/media/still-picker.jpg')],
  },
  twitter: { card: 'summary_large_image' },
  icons: { icon: asset('/icon.svg') },
  other: { 'site-kind': 'software', 'page-type': 'software' },
};

export const viewport = { width: 'device-width', initialScale: 1, viewportFit: 'cover', themeColor: '#0a0d14' };

export default function RootLayout({ children }) {
  return (
    // The guard scripts below add classes to <html> before hydration, so React is told to expect them.
    <html lang="en" className={`${geist.variable} ${geistMono.variable}`} data-type="software" data-radius="sharp" data-ground="sky" data-buttons="solid" data-motion="" suppressHydrationWarning>
      <head>
        {KIT_CSS.map((f) => <link key={f} rel="stylesheet" href={asset(`/assets/${f}`)} />)}
        <style dangerouslySetInnerHTML={{ __html: ROOT }} />
        {LATE_CSS.map((f) => <link key={f} rel="stylesheet" href={asset(f)} />)}
        {/* the hero's words wait for motion.js (700ms at most); the moments wait for their loader (2.5 s at most) */}
        <script dangerouslySetInnerHTML={{ __html: "document.documentElement.classList.add('m-enter');setTimeout(()=>document.documentElement.classList.add('m-enter-done'),700)" }} />
        <script dangerouslySetInnerHTML={{ __html: "document.documentElement.classList.add('mo-js');setTimeout(()=>document.documentElement.classList.add('mo-safe'),2500)" }} />
        {MOMENTS.map((f) => <link key={f} rel="modulepreload" href={asset(`/assets/${f}`)} />)}
      </head>
      <body>
        {children}
        {MODULES.map((f) => <Script key={f} type="module" src={asset(`/assets/${f}`)} strategy="afterInteractive" />)}
      </body>
    </html>
  );
}
