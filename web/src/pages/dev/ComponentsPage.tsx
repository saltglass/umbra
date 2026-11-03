import {
  ArrowDownToLine,
  ArrowUpToLine,
  Copy,
  FolderInput,
  Lock,
  Pause,
  Play,
  Plus,
  RefreshCw,
  Tags,
  Trash2,
} from "lucide-react";
import { type ReactNode, useEffect, useState } from "react";
import { toast } from "sonner";
import { Logo } from "@/components/Logo";
import { Badge, Dot, Kbd, Tag } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Dialog,
  DialogBody,
  DialogClose,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTrigger,
  SheetContent,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import {
  ContextMenu,
  ContextMenuContent,
  ContextMenuItem,
  ContextMenuSeparator,
  ContextMenuSub,
  ContextMenuSubContent,
  ContextMenuSubTrigger,
  ContextMenuTrigger,
  DropdownMenu,
  DropdownMenuCheckboxItem,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
  MenuShortcut,
} from "@/components/ui/menu";
import { Card, Field, fieldDescribedBy, Skeleton, Spinner, Textarea } from "@/components/ui/misc";
import { Banner, Notice } from "@/components/ui/notice";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { ProgressBar } from "@/components/ui/progress";
import { RadioGroup, RadioOption } from "@/components/ui/radio-group";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { type LookPreset, presets } from "@/lib/look";
import { applyAppearance } from "@/lib/theme";
import { cn } from "@/lib/utils";

/**
 * Every building block in every look and both themes, to check them once
 * rather than on every screen (development only: the route exists only in
 * `just dev`). Static pieces are shown for each look, dark and light side
 * by side; menus, dialogs and toasts open over the page, in the page's
 * look and theme (switch them at the top).
 */
export function ComponentsPage() {
  const [light, setLight] = useState(document.documentElement.classList.contains("light"));
  const [preset, setPreset] = useState<LookPreset>(
    (document.documentElement.dataset.look as LookPreset | undefined) ?? "paper",
  );
  const setTheme = (l: boolean) => {
    applyAppearance(l ? "light" : "dark", { preset });
    setLight(l);
  };
  const setLook = (p: LookPreset) => {
    applyAppearance(light ? "light" : "dark", { preset: p });
    setPreset(p);
  };
  return (
    <div className="h-full overflow-auto bg-bg">
      <header className="sticky top-0 z-10 flex flex-wrap items-center gap-3 border-b border-border bg-panel px-4 py-3">
        <Logo />
        <h1 className="m-0 text-base font-[650]">Building blocks</h1>
        <span className="text-fg-3">development only</span>
        <span className="flex-1" />
        <span className="text-fg-2">Page look:</span>
        {(Object.keys(presets) as LookPreset[]).map((p) => (
          <Button
            key={p}
            variant={p === preset ? "primary" : "default"}
            aria-pressed={p === preset}
            onClick={() => setLook(p)}
          >
            {presets[p].label}
          </Button>
        ))}
        <span className="text-fg-2">Page theme: light</span>
        <Switch checked={light} onCheckedChange={setTheme} aria-label="Light page theme" />
      </header>
      <main className="flex flex-col gap-4 px-4 py-4">
        <Both title="Buttons">
          <div className="flex flex-wrap items-center gap-2">
            <Button variant="primary">
              <Plus aria-hidden="true" />
              Add
            </Button>
            <Button>
              <Pause aria-hidden="true" />
              Pause
            </Button>
            <Button variant="ghost">
              <Play aria-hidden="true" />
              Resume
            </Button>
            <Button variant="dangerGhost">
              <Trash2 aria-hidden="true" />
              Remove
            </Button>
            <Button variant="danger">Remove and delete files</Button>
            <Button size="icon" variant="ghost" aria-label="Copy info hash">
              <Copy aria-hidden="true" />
            </Button>
            <Button disabled>Disabled</Button>
            <Button size="lg" variant="primary">
              Large
            </Button>
          </div>
        </Both>

        <Both title="Badges, tags, dots, keys">
          <div className="flex flex-wrap items-center gap-2">
            <Badge>38</Badge>
            <Badge tone="ok">
              <Lock aria-hidden="true" />
              Encrypted
            </Badge>
            <Badge tone="warn">Plain</Badge>
            <Badge tone="bad">2</Badge>
            <Badge tone="info">Incoming</Badge>
            <Badge tone="accent">Always on</Badge>
            <Badge size="sm">4</Badge>
            <Tag>open-data</Tag>
            <Tag>osm</Tag>
            <Dot />
            <Dot tone="ok" />
            <Dot tone="warn" />
            <Dot tone="bad" />
            <Kbd>/</Kbd>
            <Kbd>Del</Kbd>
          </div>
        </Both>

        <Both title="Progress">
          <div className="flex flex-col gap-3">
            {(
              [
                ["downloading", 0.34],
                ["seeding", 1],
                ["paused", 0.62],
                ["checking", 0.47],
                ["error", 0.12],
              ] as const
            ).map(([tone, v]) => (
              <div key={tone} className="flex items-center gap-2">
                <span className="w-24 text-fg-2">{tone}</span>
                <ProgressBar value={v} tone={tone} label={tone} />
                <span className="w-9 text-right text-xs text-fg-2 tabular-nums">
                  {Math.round(v * 100)}%
                </span>
              </div>
            ))}
            <ProgressBar value={0.34} size="big" label="Big" />
            <ProgressBar value={0.8} size="xs" tone="seeding" label="Small" />
          </div>
        </Both>

        <Both title="Form controls">{(id) => <FormControls id={id} />}</Both>

        <Both title="Option cards (the Remove dialog)">
          <RadioGroup defaultValue="keep">
            <RadioOption
              value="keep"
              title="Remove torrent"
              description="Stops sharing and removes it from the list. Downloaded files stay on disk."
            />
            <RadioOption
              value="delete"
              danger
              title="Remove and delete files (12.7 GB)"
              description="Also deletes the downloaded files. This can't be undone."
            />
          </RadioGroup>
        </Both>

        <Both title="Tabs">
          <Tabs
            defaultValue="general"
            className="flex flex-col rounded-lg border border-border bg-panel"
          >
            <TabsList>
              <TabsTrigger value="general">General</TabsTrigger>
              <TabsTrigger value="trackers">
                Trackers
                <Badge size="sm">4</Badge>
              </TabsTrigger>
              <TabsTrigger value="peers">
                Peers
                <Badge size="sm">38</Badge>
              </TabsTrigger>
              <TabsTrigger value="files">
                Files
                <Badge size="sm">6</Badge>
              </TabsTrigger>
            </TabsList>
            <TabsContent value="general" className="px-4 py-3.5 text-fg-2">
              The General tab.
            </TabsContent>
            <TabsContent value="trackers" className="px-4 py-3.5 text-fg-2">
              The Trackers tab.
            </TabsContent>
            <TabsContent value="peers" className="px-4 py-3.5 text-fg-2">
              The Peers tab.
            </TabsContent>
            <TabsContent value="files" className="px-4 py-3.5 text-fg-2">
              The Files tab.
            </TabsContent>
          </Tabs>
        </Both>

        <Both title="Notices and banners">
          <div className="flex flex-col gap-2">
            <Notice tone="warn">
              <span className="flex-1">
                <b>Already added.</b> archlinux-2026.10.01-x86_64.iso is already in your list
                (seeding). It has 2 trackers that the existing torrent doesn’t.
              </span>
              <Button className="flex-none">Add the new trackers to it</Button>
            </Notice>
            <Notice tone="info">Fetching details… connected to 14 peers.</Notice>
            <Notice tone="bad">The torrent file is damaged.</Notice>
            <Banner tone="bad">
              <span className="flex-1">
                VPN down: every torrent is stopped until it reconnects.
              </span>
              <Button>VPN settings</Button>
            </Banner>
            <Banner tone="warn">
              <span className="flex-1">Disk almost full: 4 GB free.</span>
              <Button>Free up space</Button>
            </Banner>
          </div>
        </Both>

        <Both title="Cards, spinner, skeletons">
          <Card className="flex flex-col gap-2.5 p-4">
            <div className="flex items-center gap-2">
              <Spinner />
              <span className="text-fg-2">Fetching details…</span>
            </div>
            <Skeleton className="w-3/4" />
            <Skeleton className="w-1/2" />
          </Card>
        </Both>

        <Section title="Menus, popovers, dialogs and toasts (in the page's theme)">
          <Overlays />
        </Section>
      </main>
    </div>
  );
}

function FormControls({ id }: { id: string }) {
  const [on, setOn] = useState(true);
  return (
    <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
      <Field id={`${id}-folder`} label="Save folder" help="Full path on the server.">
        <Input
          id={`${id}-folder`}
          defaultValue="/data/torrents"
          aria-describedby={`${id}-folder-help`}
        />
      </Field>
      <Field id={`${id}-port`} label="Peer port" error="Enter a port from 1024 to 65535.">
        <Input
          id={`${id}-port`}
          defaultValue="80"
          aria-invalid
          aria-describedby={fieldDescribedBy(`${id}-port`, { error: "x" })}
        />
      </Field>
      <Field id={`${id}-cat`} label="Category">
        <Select defaultValue="linux">
          <SelectTrigger id={`${id}-cat`}>
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="linux">linux</SelectItem>
            <SelectItem value="movies">movies</SelectItem>
            <SelectItem value="datasets">datasets</SelectItem>
          </SelectContent>
        </Select>
      </Field>
      <Field id={`${id}-magnets`} label="Magnet links">
        <Textarea id={`${id}-magnets`} rows={2} placeholder="magnet:?xt=urn:btih:…" />
      </Field>
      <div className="flex flex-wrap items-center gap-4">
        {(
          [
            ["ticked", true, "Ticked"],
            ["some", "indeterminate", "Some"],
            ["none", false, "None"],
          ] as const
        ).map(([k, checked, text]) => (
          <span key={k} className="flex items-center gap-2">
            <Checkbox id={`${id}-${k}`} defaultChecked={checked} />
            <label htmlFor={`${id}-${k}`}>{text}</label>
          </span>
        ))}
      </div>
      <div className="flex items-center gap-4">
        <span className="flex items-center gap-2">
          <Switch id={`${id}-slow`} checked={on} onCheckedChange={setOn} />
          <label htmlFor={`${id}-slow`}>Slow mode</label>
        </span>
        <span className="flex items-center gap-2 text-fg-3">
          <Switch id={`${id}-off`} disabled />
          <label htmlFor={`${id}-off`}>Disabled</label>
        </span>
      </div>
    </div>
  );
}

/**
 * ?open=menu, popover, dialog, sheet or toast starts with that one open,
 * so a screenshot can show it (a right-click menu can't be opened so).
 */
const startOpen = new URLSearchParams(window.location.search).get("open");

function Overlays() {
  const [open, setOpen] = useState(startOpen === "sheet");
  useEffect(() => {
    if (startOpen === "toast") {
      // After the Toaster has mounted, and kept open for the screenshot.
      setTimeout(() => {
        const keep = { duration: Number.POSITIVE_INFINITY };
        toast.success("Paused 3 torrents", {
          ...keep,
          action: { label: "Undo", onClick: () => {} },
        });
        toast("Download finished", {
          ...keep,
          description: "Fedora-Workstation-Live-x86_64-43.iso",
        });
        toast.error("Couldn't pause: the engine isn't running.", keep);
      }, 100);
    }
  }, []);
  return (
    <div className="flex flex-wrap items-center gap-2">
      <DropdownMenu defaultOpen={startOpen === "menu"}>
        <DropdownMenuTrigger asChild>
          <Button>Dropdown menu</Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="start">
          <DropdownMenuLabel>Theme</DropdownMenuLabel>
          <DropdownMenuCheckboxItem checked>Dark</DropdownMenuCheckboxItem>
          <DropdownMenuCheckboxItem>Light</DropdownMenuCheckboxItem>
          <DropdownMenuCheckboxItem>Match system</DropdownMenuCheckboxItem>
          <DropdownMenuSeparator />
          <DropdownMenuItem danger>Sign out</DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>

      <ContextMenu>
        <ContextMenuTrigger className="flex h-[30px] items-center rounded-sm border border-dashed border-border-2 px-3 text-fg-2">
          Right-click here
        </ContextMenuTrigger>
        <ContextMenuContent>
          <ContextMenuItem>
            <Pause aria-hidden="true" />
            Pause
            <MenuShortcut>Space</MenuShortcut>
          </ContextMenuItem>
          <ContextMenuItem>
            <RefreshCw aria-hidden="true" />
            Reannounce
          </ContextMenuItem>
          <ContextMenuSub>
            <ContextMenuSubTrigger>
              <Tags aria-hidden="true" />
              Category
            </ContextMenuSubTrigger>
            <ContextMenuSubContent>
              <ContextMenuItem>linux</ContextMenuItem>
              <ContextMenuItem>movies</ContextMenuItem>
            </ContextMenuSubContent>
          </ContextMenuSub>
          <ContextMenuSub>
            <ContextMenuSubTrigger>
              <ArrowUpToLine aria-hidden="true" />
              Queue
            </ContextMenuSubTrigger>
            <ContextMenuSubContent>
              <ContextMenuItem>
                <ArrowUpToLine aria-hidden="true" />
                Move to top
              </ContextMenuItem>
              <ContextMenuItem>
                <ArrowDownToLine aria-hidden="true" />
                Move to bottom
              </ContextMenuItem>
            </ContextMenuSubContent>
          </ContextMenuSub>
          <ContextMenuItem>
            <FolderInput aria-hidden="true" />
            Move to…
          </ContextMenuItem>
          <ContextMenuSeparator />
          <ContextMenuItem danger>
            <Trash2 aria-hidden="true" />
            Remove…
            <MenuShortcut>Del</MenuShortcut>
          </ContextMenuItem>
        </ContextMenuContent>
      </ContextMenu>

      <Popover defaultOpen={startOpen === "popover"}>
        <PopoverTrigger asChild>
          <Button>Popover</Button>
        </PopoverTrigger>
        <PopoverContent align="start" className="w-64">
          <Field id="pop-down" label="Download limit (KB/s)" help="0 is no limit.">
            <Input id="pop-down" defaultValue="0" aria-describedby="pop-down-help" />
          </Field>
        </PopoverContent>
      </Popover>

      <Dialog defaultOpen={startOpen === "dialog"}>
        <DialogTrigger asChild>
          <Button>Dialog</Button>
        </DialogTrigger>
        <DialogContent width={520}>
          <DialogHeader
            title="Remove 3 torrents?"
            description="Choose what happens to their files."
          />
          <DialogBody>
            <RadioGroup defaultValue="keep">
              <RadioOption
                value="keep"
                title="Remove torrent"
                description="Downloaded files stay on disk."
              />
              <RadioOption value="delete" danger title="Remove and delete files (12.7 GB)" />
            </RadioGroup>
          </DialogBody>
          <DialogFooter>
            <span className="flex-1" />
            <DialogClose asChild>
              <Button>Cancel</Button>
            </DialogClose>
            <Button variant="primary">Remove</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog open={open} onOpenChange={setOpen}>
        <DialogTrigger asChild>
          <Button>Sheet</Button>
        </DialogTrigger>
        <SheetContent title="Menu">
          <Button variant="ghost" className="justify-start">
            Settings
          </Button>
          <Button variant="ghost" className="justify-start">
            Logs
          </Button>
        </SheetContent>
      </Dialog>

      <Button
        onClick={() =>
          toast.success("Paused 3 torrents", { action: { label: "Undo", onClick: () => {} } })
        }
      >
        Toast with Undo
      </Button>
      <Button
        onClick={() =>
          toast("Download finished", { description: "Fedora-Workstation-Live-x86_64-43.iso" })
        }
      >
        Toast
      </Button>
      <Button onClick={() => toast.error("Couldn't pause: the engine isn't running.")}>
        Error toast
      </Button>
    </div>
  );
}

function Section({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className="rounded-lg border border-border bg-panel p-4">
      <h2 className="m-0 mb-3 text-sm font-[650]">{title}</h2>
      {children}
    </section>
  );
}

/** Shows children in every look, each in its dark and light theme, side by side. */
function Both({
  title,
  children,
}: {
  title: string;
  children: ReactNode | ((id: string) => ReactNode);
}) {
  const render = (id: string) => (typeof children === "function" ? children(id) : children);
  return (
    <section>
      <h2 className="m-0 mb-2 text-sm font-[650] text-fg-2">{title}</h2>
      <div className="grid grid-cols-1 gap-3 lg:grid-cols-2 2xl:grid-cols-4">
        {(Object.keys(presets) as LookPreset[]).flatMap((look) =>
          (["dark", "light"] as const).map((t) => (
            <div
              key={`${look}-${t}`}
              data-look={look}
              className={cn(t, "rounded-lg border border-border bg-bg p-4 text-fg")}
            >
              <div className="mb-2 text-xs text-fg-3">
                {presets[look].label}, {t}
              </div>
              {render(`${title.replace(/\W+/g, "-")}-${look}-${t}`)}
            </div>
          )),
        )}
      </div>
    </section>
  );
}
