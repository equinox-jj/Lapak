import "server-only";
import createClient from "openapi-fetch";
import type { paths } from "./schema";

/** Typed client for the Go API. Server only: browser code calls Next.js instead. */
export const api = createClient<paths>({
  baseUrl: process.env.API_URL ?? "http://localhost:8090",
  fetch: (request) => fetch(request, { signal: AbortSignal.timeout(10_000) }),
});
