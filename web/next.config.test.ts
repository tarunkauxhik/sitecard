import { afterEach, expect, it, vi } from "vitest";

afterEach(() => vi.unstubAllEnvs());

it.each(["production", "development"] as const)("only allows localhost in the development CSP (%s)", async (env) => {
  vi.resetModules();
  vi.stubEnv("NODE_ENV", env);
  const { default: config } = await import("./next.config");
  expect(config.devIndicators).toBe(false);
  const [route] = await config.headers!();
  const csp = route.headers.find(({ key }) => key === "Content-Security-Policy")?.value;
  const connect = csp?.split("; ").find((directive) => directive.startsWith("connect-src "));
  expect(connect).toBe("connect-src 'self' https://api.viratkohli.tech" + (env === "development" ? " http://localhost:8090" : ""));
});
