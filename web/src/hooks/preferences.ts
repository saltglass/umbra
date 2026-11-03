import { queryOptions, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect } from "react";
import { api, type Preferences, unwrap } from "@/api/client";
import { applyAppearance, defaultTheme, type Theme } from "@/lib/theme";

/** This user's UI preferences, saved on the server. */
export const preferencesQuery = queryOptions({
  queryKey: ["preferences"],
  queryFn: () => unwrap(api.GET("/me/preferences")),
  staleTime: Number.POSITIVE_INFINITY,
});

/**
 * Reads and changes preferences. A change shows at once and is then saved;
 * if saving fails, the server's copy comes back.
 */
export function usePreferences() {
  const qc = useQueryClient();
  const { data } = useQuery(preferencesQuery);
  const theme: Theme = data?.theme ?? defaultTheme;

  const look = data?.look;
  const loaded = data !== undefined;
  // Only once the saved choices are here: until then the page keeps what
  // index.html applied from the last visit, rather than flashing the defaults.
  useEffect(() => {
    if (loaded) applyAppearance(theme, look);
  }, [loaded, theme, look]);

  // Follow the device while "Match system" is chosen.
  useEffect(() => {
    if (!loaded || theme !== "system" || !window.matchMedia) return;
    const mq = window.matchMedia("(prefers-color-scheme: light)");
    const onChange = () => applyAppearance("system", look);
    mq.addEventListener("change", onChange);
    return () => mq.removeEventListener("change", onChange);
  }, [loaded, theme, look]);

  const save = useMutation({
    mutationFn: (next: Preferences) => unwrap(api.PUT("/me/preferences", { body: next })),
    onMutate: (next) => qc.setQueryData(preferencesQuery.queryKey, next),
    onSettled: () => qc.invalidateQueries({ queryKey: preferencesQuery.queryKey }),
  });

  const update = (change: Partial<Preferences>) => save.mutate({ ...(data ?? {}), ...change });

  return {
    preferences: data ?? {},
    theme,
    setTheme: (t: Theme) => update({ theme: t }),
    update,
  };
}
