import { mx, pattern, website } from "./free.ts";
import { apollo, findymail, hunter, pdl, prospeo } from "./paid.ts";
import type { Provider } from "./types.ts";

export * from "./types.ts";
export { emailCandidates, isPublicDomain, parseHomepage } from "./free.ts";
export { isPrivateIp, isSafeHost, readTextLimited } from "./net.ts";
export { normalizeUrl } from "./paid.ts";
export { detectTech } from "./tech.ts";

export const PROVIDERS: Record<string, Provider> = Object.fromEntries(
  [website, pattern, mx, hunter, apollo, prospeo, findymail, pdl].map((p) => [p.id, p]),
);

export function providerList(): Provider[] {
  return Object.values(PROVIDERS);
}
