import { bouncer } from "./bouncer.ts";
import { datagma } from "./datagma.ts";
import { kickbox } from "./kickbox.ts";
import { builtwith } from "./builtwith.ts";
import { enrow } from "./enrow.ts";
import { rocketreach } from "./rocketreach.ts";
import { companiesHouse } from "./companiesHouse.ts";
import { dropcontact } from "./dropcontact.ts";
import { mx, pattern, website } from "./free.ts";
import { neverbounce } from "./neverbounce.ts";
import { leadmagic } from "./leadmagic.ts";
import { lusha } from "./lusha.ts";
import { apollo, findymail, hunter, pdl, prospeo } from "./paid.ts";
import { zerobounce } from "./zerobounce.ts";
import type { Provider } from "./types.ts";

export * from "./types.ts";
export { emailCandidates, isPublicDomain, parseHomepage } from "./free.ts";
export { isPrivateIp, isSafeHost, readTextLimited } from "./net.ts";
export { emailHash, normalizeUrl } from "./paid.ts";
export { detectTech } from "./tech.ts";

export const PROVIDERS: Record<string, Provider> = Object.fromEntries(
  [website, pattern, mx, hunter, apollo, prospeo, findymail, leadmagic, dropcontact, lusha, pdl, builtwith, zerobounce, neverbounce, bouncer, kickbox, enrow, rocketreach, datagma, companiesHouse].map((p) => [p.id, p]),
);

export function providerList(): Provider[] {
  return Object.values(PROVIDERS);
}
