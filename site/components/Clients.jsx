import SectionHead from '@/components/SectionHead';

// What goes in and what comes out: the spec formats PlugIt reads, and the MCP clients it installs into.
// diagram.js draws it with the real marks (icons.mjs fetched them into public/assets/icons).
const DIAGRAM = {
  layout: 'bowtie',
  phoneLoop: true, // the kit holds diagrams still under 640px; this one loops on phones too
  alt: 'OpenAPI, Postman and GraphQL specs go into PlugIt, which serves their tools to Claude, Codex, Cursor and VS Code.',
  sources: [
    { label: 'OpenAPI', icon: 'openapi', sub: '3.0, 3.1, Swagger 2.0' },
    { label: 'Postman', icon: 'postman', sub: 'v2.0, v2.1' },
    { label: 'GraphQL', icon: 'graphql', sub: 'SDL, introspection' },
  ],
  core: { label: 'PlugIt', icon: 'ui:plug' },
  targets: [
    { label: 'Claude', icon: 'claude', sub: 'Desktop and Code' },
    { label: 'Codex', icon: 'openai', sub: 'OpenAI' },
    { label: 'Cursor', icon: 'cursor', sub: 'mcp.json' },
    { label: 'VS Code', icon: 'visual-studio-code', sub: 'GitHub Copilot' },
  ],
};

// The diagram loops while it is on screen, phones included (the owner's choice), with no pause button.
export default function Clients() {
  return (
    <section className="section" id="clients" aria-labelledby="clients-h">
      <div className="wrap">
        <SectionHead
          id="clients-h"
          title="Installs into 8 MCP clients"
          lead="Claude Desktop, Claude Code, Codex, Cursor, VS Code, Windsurf, Gemini CLI and LM Studio each get their entry from plugit install. Any other client connects over stdio."
        />
        <div className="grid grid--top">
          <div className="span-5">
            <ul className="facts">
              <li>Reads OpenAPI 3.0 and 3.1, Swagger 2.0, Postman, GraphQL and HAR captures</li>
              <li>Signs in with API keys, basic auth or OAuth2</li>
              <li>Parses all 1,307 of GitHub&rsquo;s operations and 611 of Stripe&rsquo;s 612</li>
            </ul>
            <p className="facts-link"><a className="link" href="https://github.com/swayam5342/plugit#readme">Read the README</a></p>
          </div>
          <div className="frame frame--split span-6 start-7">
            <div className="dg" data-diagram="">
              <script type="application/json" dangerouslySetInnerHTML={{ __html: JSON.stringify(DIAGRAM) }} />
            </div>
          </div>
        </div>
      </div>
    </section>
  );
}
