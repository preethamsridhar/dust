// Where a cell's value came from, in words, for the cell panel.

const BUILT_IN: Record<string, string> = {
  claude: "Claude",
  manual: "Typed by hand",
  mcp: "Written by an agent (MCP)",
  webhook: "Inbound webhook",
  lookup: "Another table (lookup)",
  score: "Lead score rules",
};

export function sourceName(id: string, providers: { id: string; name: string }[]): string {
  return BUILT_IN[id] ?? providers.find((p) => p.id === id)?.name ?? id;
}
