import { type QueryKey, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { type ReactNode, useEffect, useId, useRef, useState } from "react";
import { RequestError } from "@/api/client";
import { Input } from "@/components/ui/input";
import { errorText } from "@/hooks/torrents";
import { cn } from "@/lib/utils";

/**
 * The settings pages' pieces (umbra.css .spage, .sec, .set): a page with
 * its title and lead, sections with a title and a line of description, and
 * rows of a setting's name, its help and its control.
 *
 * Changes save automatically (the design): switches at once, boxes when
 * they're left or Enter is pressed. A field the server refuses shows its
 * reason under it, and the page keeps what was typed.
 */
export function SettingsPage({
  title,
  lead,
  children,
}: {
  title: string;
  lead: string;
  children: ReactNode;
}) {
  return (
    <main className="min-w-0 flex-1 overflow-auto px-4 pt-7 pb-6 sm:px-10">
      <div className="max-w-[760px]">
        <h1 className="m-0 mb-1 font-display text-[24px] font-semibold tracking-[-0.015em]">
          {title}
        </h1>
        <p className="m-0 mb-[22px] text-[13.5px] text-fg-2">{lead}</p>
        {children}
      </div>
    </main>
  );
}

export function Section({
  title,
  description,
  children,
  className,
}: {
  title?: ReactNode;
  description?: ReactNode;
  children?: ReactNode;
  className?: string;
}) {
  return (
    <section className={cn("mb-4 rounded-lg border border-border bg-panel", className)}>
      {title && (
        <h2
          className={cn(
            "m-0 flex items-center gap-2 px-[18px] pt-3.5 text-sm font-[650]",
            !description && "pb-3",
          )}
        >
          {title}
        </h2>
      )}
      {description && (
        <p className="m-0 px-[18px] pt-0.5 pb-3 text-[12.5px] text-fg-2">{description}</p>
      )}
      {children}
    </section>
  );
}

/** One setting: its name and help on the left, the control on the right. */
export function Row({
  label,
  help,
  error,
  htmlFor,
  children,
  wide,
}: {
  label: ReactNode;
  help?: ReactNode;
  error?: string;
  /** The control's id, so the name labels it. */
  htmlFor?: string;
  children: ReactNode;
  /** The control below the name (lists, long boxes) instead of beside it. */
  wide?: boolean;
}) {
  return (
    <div
      className={cn(
        "flex gap-2.5 border-t border-border px-[18px] py-[13px] sm:gap-6",
        wide ? "flex-col gap-2.5" : "flex-col sm:flex-row sm:items-center sm:justify-between",
      )}
    >
      <div className="min-w-0 flex-1">
        <label htmlFor={htmlFor} className="block text-[13.5px] font-[550]">
          {label}
        </label>
        {help && <div className="mt-0.5 text-[12.5px] leading-[1.45] text-fg-3">{help}</div>}
        {error && (
          <div
            id={htmlFor ? `${htmlFor}-error` : undefined}
            role="alert"
            className="mt-1 text-[12.5px] text-bad"
          >
            {error}
          </div>
        )}
      </div>
      <div className={cn("flex flex-none items-center gap-2", wide && "w-full")}>{children}</div>
    </div>
  );
}

/** A number box that saves on leaving it or Enter; empty is `empty`. */
export function NumberBox({
  id,
  value,
  onCommit,
  unit,
  placeholder,
  empty = 0,
  invalid,
  step = "1",
}: {
  id: string;
  value: number | undefined;
  onCommit: (v: number) => void;
  unit?: string;
  placeholder?: string;
  empty?: number;
  invalid?: boolean;
  step?: string;
}) {
  const [text, setText] = useState(value == null || value === empty ? "" : String(value));
  useEffect(() => setText(value == null || value === empty ? "" : String(value)), [value, empty]);
  const commit = () => {
    const v = text.trim() === "" ? empty : Number(text.replace(",", "."));
    if (Number.isFinite(v) && v !== value) onCommit(v);
  };
  return (
    <>
      <Input
        id={id}
        inputMode="decimal"
        value={text}
        step={step}
        placeholder={placeholder}
        onChange={(e) => setText(e.target.value)}
        onBlur={commit}
        onKeyDown={(e) => e.key === "Enter" && commit()}
        aria-invalid={invalid}
        aria-describedby={invalid ? `${id}-error` : undefined}
        className="w-24 text-right font-mono tabular-nums"
      />
      {unit && <span className="w-10 text-fg-2">{unit}</span>}
    </>
  );
}

/** A text box that saves on leaving it or Enter. */
export function TextBox({
  id,
  value,
  onCommit,
  placeholder,
  invalid,
  mono,
  className,
}: {
  id: string;
  value: string;
  onCommit: (v: string) => void;
  placeholder?: string;
  invalid?: boolean;
  mono?: boolean;
  className?: string;
}) {
  const [text, setText] = useState(value);
  useEffect(() => setText(value), [value]);
  const commit = () => text !== value && onCommit(text.trim());
  return (
    <Input
      id={id}
      value={text}
      placeholder={placeholder}
      onChange={(e) => setText(e.target.value)}
      onBlur={commit}
      onKeyDown={(e) => e.key === "Enter" && commit()}
      aria-invalid={invalid}
      aria-describedby={invalid ? `${id}-error` : undefined}
      className={cn(mono && "font-mono text-xs", className)}
    />
  );
}

/**
 * One settings group, read and saved whole: save() sends the group with a
 * change; errors are the server's reasons by field. The status line says
 * whether it saved. settled() waits for the last save (a box saves as it's
 * left, which is also when a button beside it is clicked), and latest() is
 * the group as last saved.
 */
export function useSettingsGroup<T extends object>(
  key: QueryKey,
  read: () => Promise<T>,
  write: (v: T) => Promise<T>,
) {
  const qc = useQueryClient();
  const { data } = useQuery({ queryKey: key, queryFn: read });
  const [errors, setErrors] = useState<Record<string, string>>({});
  const last = useRef<Promise<unknown>>(Promise.resolve());
  const m = useMutation({
    mutationFn: write,
    onSuccess: (saved) => {
      qc.setQueryData(key, saved);
      setErrors({});
    },
    onError: (err) =>
      setErrors(
        err instanceof RequestError && Object.keys(err.fields).length
          ? err.fields
          : { "": errorText(err) },
      ),
  });
  return {
    data,
    errors,
    status: m.isPending
      ? "Saving…"
      : m.isError
        ? "Not saved: see above."
        : m.isSuccess
          ? "Saved."
          : "Changes save automatically.",
    save: (change: Partial<T>) => {
      if (data) last.current = m.mutateAsync({ ...data, ...change }).catch(() => undefined);
    },
    settled: () => last.current,
    latest: () => qc.getQueryData<T>(key),
  };
}

export function SaveStatus({ status, error }: { status: string; error?: string }) {
  return (
    <p
      role="status"
      className={cn("mt-[18px] mb-0 text-[12.5px]", error ? "text-bad" : "text-fg-3")}
    >
      {error || status}
    </p>
  );
}

/** A unique id for a page's controls. */
export function useIds<K extends string>(...names: K[]): Record<K, string> {
  const base = useId();
  return Object.fromEntries(names.map((n) => [n, `${base}-${n}`])) as Record<K, string>;
}
