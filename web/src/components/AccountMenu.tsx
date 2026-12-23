import { useQuery } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { LogOut, SunMoon, User } from "lucide-react";
import { authStateQuery, useLogout } from "@/hooks/auth";
import { usePreferences } from "@/hooks/preferences";
import type { Theme } from "@/lib/theme";
import { platform } from "@/platform";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "./ui/menu";

const themes: { id: Theme; label: string }[] = [
  { id: "dark", label: "Dark" },
  { id: "light", label: "Light" },
  { id: "system", label: "Match system" },
];

/** The round account button: theme choice and sign out (only the theme in the app). */
export function AccountMenu() {
  const { data: state } = useQuery(authStateQuery);
  const { theme, setTheme } = usePreferences();
  const logout = useLogout();
  const navigate = useNavigate();
  const { signIn } = platform();
  const name = state?.user?.username;
  const initial = !signIn ? (
    <SunMoon className="size-3.5" aria-hidden="true" />
  ) : name ? (
    name.slice(0, 1).toUpperCase()
  ) : (
    <User className="size-3.5" aria-hidden="true" />
  );

  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        aria-label={signIn ? "Account menu" : "Theme"}
        className="inline-flex size-[30px] flex-none cursor-pointer items-center justify-center rounded-full border border-border-2 bg-raised text-xs font-semibold text-fg-2"
      >
        {initial}
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="min-w-[200px]">
        {signIn && (
          <div className="px-[9px] pt-1 pb-2 text-xs text-fg-3">
            {name ? (
              <>
                Signed in as <span className="font-semibold text-fg-2">{name}</span>
              </>
            ) : (
              "Signed in without an account"
            )}
          </div>
        )}
        <DropdownMenuLabel className="text-[11px] uppercase tracking-[0.06em]">
          Theme
        </DropdownMenuLabel>
        <DropdownMenuRadioGroup value={theme} onValueChange={(v) => setTheme(v as Theme)}>
          {themes.map((t) => (
            <DropdownMenuRadioItem key={t.id} value={t.id}>
              {t.label}
            </DropdownMenuRadioItem>
          ))}
        </DropdownMenuRadioGroup>
        {signIn && (
          <>
            <DropdownMenuSeparator />
            <DropdownMenuItem
              onSelect={() =>
                logout.mutate(undefined, {
                  onSuccess: () => navigate({ to: "/login", search: { redirect: undefined } }),
                })
              }
            >
              <LogOut aria-hidden="true" />
              Sign out
            </DropdownMenuItem>
          </>
        )}
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
