import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { App } from "./App.tsx";
import { api, setToken } from "./lib/api.ts";
import { SSO_ERROR_KEY, ssoReturn } from "./lib/team.ts";
import "@fontsource-variable/outfit";
import "./index.css";

// Back from single sign-on: trade the one-time code for a session (or keep the problem for the
// sign-in screen), then take it out of the address bar before the app reads its route.
async function finishSignOn() {
  const back = ssoReturn(location.hash);
  if (!back) return;
  history.replaceState(null, "", location.pathname + location.search);
  if ("error" in back) return sessionStorage.setItem(SSO_ERROR_KEY, back.error);
  try {
    setToken((await api.ssoExchange(back.code)).token);
  } catch (e) {
    sessionStorage.setItem(SSO_ERROR_KEY, (e as Error).message);
  }
}

void finishSignOn().then(() =>
  createRoot(document.getElementById("root")!).render(
    <StrictMode>
      <App />
    </StrictMode>,
  ),
);
