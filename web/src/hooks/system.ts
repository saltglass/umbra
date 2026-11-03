import { queryOptions, useQuery } from "@tanstack/react-query";
import { api, unwrap } from "@/api/client";

/** The server's version and when it started (GET /system/status). */
export const systemStatusQuery = queryOptions({
  queryKey: ["system", "status"],
  queryFn: () => unwrap(api.GET("/system/status")),
  // The version only changes with a restart, which reloads the page anyway.
  staleTime: Number.POSITIVE_INFINITY,
});

/**
 * The version as shown under the logo: a release's tag ("v0.1.0"), a
 * development build's `git describe` ("v0.1.0-3-g7c71f35-dirty"), a commit
 * ("08e5c64") or "dev". A bare release number gets its "v".
 */
export function versionLabel(version: string): string {
  return /^\d+\.\d+/.test(version) ? `v${version}` : version;
}

/** The version label, or undefined until the server has answered. */
export function useVersion(): string | undefined {
  const { data } = useQuery(systemStatusQuery);
  return data ? versionLabel(data.version) : undefined;
}
