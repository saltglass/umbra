import { X } from "lucide-react";
import { useId, useState } from "react";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import type { Torrent } from "@/lib/torrents";
import { cn } from "@/lib/utils";

/**
 * Tags: chips with a box to type a new one (Enter or comma adds it,
 * Backspace on an empty box takes the last one back). Tags in use are
 * suggested. A new tag needs no setting up (docs/ui-plan.md).
 */
export function TagInput({
  id,
  value,
  onChange,
  known,
  label,
}: {
  id?: string;
  value: string[];
  onChange: (tags: string[]) => void;
  known: string[];
  label?: string;
}) {
  const [text, setText] = useState("");
  const listId = useId();
  const add = (raw: string) => {
    const tag = raw.trim().replace(/,$/, "").trim();
    if (tag && !value.includes(tag)) onChange([...value, tag]);
    setText("");
  };
  return (
    <div
      className={cn(
        "flex min-h-8 w-full flex-wrap items-center gap-1 rounded-sm border border-border-2 bg-panel-2 px-2 py-1",
        "focus-within:border-accent focus-within:shadow-[0_0_0_3px_var(--focus-ring)]",
      )}
    >
      {value.map((t) => (
        <span
          key={t}
          className="inline-flex h-[20px] items-center gap-0.5 rounded-xs border border-border bg-raised pr-0.5 pl-1.5 text-[11.5px] text-fg-2"
        >
          {t}
          <button
            type="button"
            aria-label={`Remove tag ${t}`}
            onClick={() => onChange(value.filter((x) => x !== t))}
            className="flex size-4 cursor-pointer items-center justify-center rounded border-0 bg-transparent text-fg-3 hover:text-fg"
          >
            <X className="size-3" aria-hidden="true" />
          </button>
        </span>
      ))}
      <input
        id={id}
        aria-label={label}
        list={listId}
        value={text}
        onChange={(e) => {
          if (e.target.value.endsWith(",")) add(e.target.value);
          else setText(e.target.value);
        }}
        onKeyDown={(e) => {
          if (e.key === "Enter" && text.trim()) {
            e.preventDefault();
            add(text);
          } else if (e.key === "Backspace" && !text && value.length) {
            onChange(value.slice(0, -1));
          }
        }}
        onBlur={() => text.trim() && add(text)}
        placeholder={value.length ? "" : "Add tag…"}
        className="h-5 min-w-[80px] flex-1 border-0 bg-transparent text-[12.5px] text-fg outline-none placeholder:text-fg-3"
      />
      <datalist id={listId}>
        {known
          .filter((k) => !value.includes(k))
          .map((k) => (
            <option key={k} value={k} />
          ))}
      </datalist>
    </div>
  );
}

/**
 * The Tags button's editor, for torrents already added: each tag in use
 * ticked when every chosen torrent has it, a dash when some do; a box adds
 * a new one. In a popover by its button, or (TagsList alone) in a dialog
 * from the right-click menu.
 */
export function TagsEditor({ trigger, ...props }: TagsListProps & { trigger: React.ReactNode }) {
  return (
    <Popover>
      <PopoverTrigger asChild>{trigger}</PopoverTrigger>
      <PopoverContent align="start" className="w-[260px] p-2">
        <TagsList {...props} />
      </PopoverContent>
    </Popover>
  );
}

type TagsListProps = {
  torrents: Torrent[];
  known: string[];
  onChange: (add: string[], remove: string[]) => void;
};

export function TagsList({ torrents, known, onChange }: TagsListProps) {
  const [extra, setExtra] = useState<string[]>([]);
  const all = [...new Set([...known, ...torrents.flatMap((t) => t.tags)])].sort((a, b) =>
    a.localeCompare(b),
  );
  const have = (tag: string) => torrents.filter((t) => t.tags.includes(tag)).length;
  return (
    <div>
      <div className="px-1.5 pt-0.5 pb-1.5 text-xs font-semibold text-fg-3">
        Tags of {torrents.length === 1 ? "this torrent" : `${torrents.length} torrents`}
      </div>
      <ul className="m-0 flex max-h-[240px] list-none flex-col overflow-y-auto p-0">
        {all.map((tag) => {
          const n = have(tag);
          const checked = n === torrents.length ? true : n === 0 ? false : "indeterminate";
          const boxId = `tag-${tag}`;
          return (
            <li
              key={tag}
              className="flex h-[30px] items-center gap-2 rounded-sm px-1.5 hover:bg-hover"
            >
              <Checkbox
                id={boxId}
                checked={checked}
                onCheckedChange={() =>
                  checked === true ? onChange([], [tag]) : onChange([tag], [])
                }
              />
              <label htmlFor={boxId} className="min-w-0 flex-1 truncate">
                {tag}
              </label>
            </li>
          );
        })}
        {all.length === 0 && <li className="px-1.5 py-2 text-fg-3">No tags yet.</li>}
      </ul>
      <form
        className="mt-2 flex gap-1.5 border-t border-border pt-2"
        onSubmit={(e) => {
          e.preventDefault();
          if (extra.length) onChange(extra, []);
          setExtra([]);
        }}
      >
        <TagInput value={extra} onChange={setExtra} known={[]} label="New tag" />
        <Button type="submit" disabled={!extra.length}>
          Add
        </Button>
      </form>
    </div>
  );
}
