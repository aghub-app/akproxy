function quote(value: string): string {
  return "'" + value.replaceAll("'", "'\"'\"'") + "'";
}

function dotenvValue(value: string): string {
  const escaped = value.replaceAll("\\", "\\\\").replaceAll('"', '\\"').replaceAll("\n", "\\n").replaceAll("\r", "\\r");
  return `"${escaped}"`;
}

export function openaiEnv(address: string, key: string): string {
  const base = address.replace(/\/$/, "") + "/v1";
  return `OPENAI_API_KEY=${dotenvValue(key)}\nOPENAI_BASE_URL=${dotenvValue(base)}`;
}

export function curlCommands(address: string, key: string, model: string) {
  const base = address.replace(/\/$/, "");
  const bearer = `  -H ${quote(`Authorization: Bearer ${key}`)}`;
  const postOpenAI = (path: string, body: object) => [
    `curl ${quote(base + path)} \\`,
    bearer + " \\",
    "  -H 'Content-Type: application/json' \\",
    `  -d ${quote(JSON.stringify(body, null, 2))}`,
  ].join("\n");
  const postAnthropic = [
    `curl ${quote(base + "/v1/messages")} \\`,
    `  -H ${quote(`x-api-key: ${key}`)} \\`,
    "  -H 'anthropic-version: 2023-06-01' \\",
    "  -H 'Content-Type: application/json' \\",
    `  -d ${quote(JSON.stringify({ model, max_tokens: 1024, messages: [{ role: "user", content: "Hello!" }] }, null, 2))}`,
  ].join("\n");
  return [
    { title: "获取模型", command: `curl ${quote(base + "/v1/models")} \\\n${bearer}` },
    { title: "Chat Completions", command: postOpenAI("/v1/chat/completions", { model, messages: [{ role: "user", content: "Hello!" }] }) },
    { title: "Responses API", command: postOpenAI("/v1/responses", { model, input: "Hello!" }) },
    { title: "Anthropic Messages", command: postAnthropic },
  ];
}
