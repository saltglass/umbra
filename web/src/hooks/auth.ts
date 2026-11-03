import { queryOptions, useMutation, useQueryClient } from "@tanstack/react-query";
import { api, unwrap } from "@/api/client";

/** Whether this browser is signed in, and whether setup is needed. */
export const authStateQuery = queryOptions({
  queryKey: ["auth", "state"],
  queryFn: () => unwrap(api.GET("/auth/state")),
  staleTime: 30_000,
});

/** Signs out, then forgets everything cached for the old session. */
export function useLogout() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () => unwrap(api.POST("/auth/logout")),
    onSuccess: () => qc.clear(),
  });
}
