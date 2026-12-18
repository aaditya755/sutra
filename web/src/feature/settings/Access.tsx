import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Activity, LogOut, RefreshCw, ShieldCheck } from "lucide-react";
import { api, nsPath, toQuery } from "@/services/api";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { ConfirmDialog } from "@/components/ui/ConfirmDialog";
import { SectionCard } from "@/components/SectionCard";
import { logout } from "../auth/authStore";
import type { AccessRole, WhoAmI } from "@/types/sutra.types";

const grants = {
  metadata: "See status counts", start: "Start workflows", signal: "Send signals",
  cancel: "Request cancellation", terminate: "Terminate runs",
  "workflow.work": "Process workflow tasks", "activity.work": "Process activity tasks",
};
const split = (s: string) => s.split(",").map(v => v.trim()).filter(Boolean);

export function useRoles(ns: string) {
  return useQuery({ queryKey: ["roles", ns], enabled: !!ns && ns !== "*",
    queryFn: () => api.get<{roles: AccessRole[]}>(nsPath(ns, "/roles")) });
}

export function Roles({ ns }: { ns: string }) {
  const qc = useQueryClient();
  const roles = useRoles(ns);
  const [creating, setCreating] = useState(false);
  const [retiring, setRetiring] = useState("");
  const change = useMutation({
    mutationFn: (role: AccessRole | string) => typeof role === "string"
      ? api.delete(nsPath(ns, "/roles/" + encodeURIComponent(role)))
      : api.post(nsPath(ns, "/roles"), role),
    onSuccess: async () => {
      setCreating(false);
      setRetiring("");
      await Promise.all(["roles", "api-keys", "security-events"].map(k => qc.invalidateQueries({queryKey:[k,ns]})));
    },
  });
  return <SectionCard title="Custom roles" actions={<Button size="sm" variant="outline" onClick={() => {change.reset(); setCreating(!creating);}}>{creating ? "Close" : "New role"}</Button>}>
    <p className="text-sm text-muted-foreground">Each grant requires both an allowed queue and an allowed workflow type. Create a new role to change permissions.</p>
    {creating && <form className="my-4 space-y-4 rounded-lg border bg-muted/20 p-4 text-sm" onSubmit={e => {
      e.preventDefault();
      const data = new FormData(e.currentTarget);
      change.mutate({name:`custom:${String(data.get("role"))}`, queues:split(String(data.get("queues"))),
        workflow_types:split(String(data.get("types"))), permissions:data.getAll("permission").map(String)});
    }}>
      <div className="grid gap-3 md:grid-cols-3">
        <label>Role name<Input name="role" required pattern="[a-z][a-z0-9_\-]{0,47}" placeholder="payments-support" /></label>
        <label>Queues<Input name="queues" required placeholder="billing, payments" /></label>
        <label>Workflow types<Input name="types" required placeholder="Invoice, Payment" /></label>
      </div>
      <fieldset className="grid gap-2 sm:grid-cols-2">
        <legend className="mb-2 font-medium">Allowed actions</legend>
        {Object.entries(grants).map(([value,label]) => <label key={value} className="flex items-center gap-2">
          <input type="checkbox" name="permission" value={value} />{label}
        </label>)}
      </fieldset>
      <p className="text-xs text-muted-foreground">Use exact names separated by commas. Processing tasks allows access to their data. Only status counts are shown in the restricted console.</p>
      <Button type="submit" disabled={change.isPending}>Save role</Button>
    </form>}
    {(roles.error || change.error) && <p className="text-sm text-destructive" role="alert">{(roles.error ?? change.error)?.message}</p>}
    {roles.isLoading && <p>Loading roles…</p>}
    {roles.data?.roles.map(r => <div key={r.name} className="mt-3 flex items-center justify-between gap-3 border-t pt-3 text-sm">
      <div className="min-w-0 break-words"><strong>{r.name}</strong>
        <p className="text-muted-foreground">{r.queues.join(", ")} · {r.workflow_types.join(", ")}</p>
        <p>{r.permissions.map(a => grants[a as keyof typeof grants]).join(" · ")}</p>
      </div>
      <Button variant="destructiveOutline" size="sm" onClick={() => setRetiring(r.name)}>Retire</Button>
    </div>)}
    <ConfirmDialog open={!!retiring} title="Retire role?" requireText={retiring} tone="danger"
      description="This revokes every key using this role. The role name stays reserved."
      onConfirm={() => change.mutate(retiring)} onCancel={() => setRetiring("")} loading={change.isPending} confirmLabel="Retire role" />
  </SectionCard>;
}

type AuditRow = {id:number; at:string; actor:string; action:string; target?:string; details:Record<string,unknown>};
const labels: Record<string,string> = {
  "key.create":"Key created","key.replace":"Replacement issued","key.revoke":"Key revoked",
  "role.create":"Role created","role.retire":"Role retired","namespace.policy":"Protection changed",
  "namespace.delete":"Deletion requested","namespace.cancel":"Deletion cancelled","namespace.retry":"Deletion retried",
};
export function SecurityEvents({ ns }: {ns:string}) {
  const [action, setAction] = useState("");
  const [pages,setPages] = useState<number[]>([]);
  const before = pages[pages.length-1];
  const events = useQuery({queryKey:["security-events",ns,action,before],refetchInterval:before ? false : 15000,
    queryFn:()=>api.get<{events:AuditRow[];next?:number}>(nsPath(ns,"/security-events")+toQuery({action,before}))});
  return <SectionCard title={<span className="flex items-center gap-2"><ShieldCheck size={18}/>Security activity</span>}
    actions={<Button variant="outline" size="sm" onClick={()=>void events.refetch()}><RefreshCw size={14}/>Refresh</Button>}>
    <div className="flex flex-wrap items-center justify-between gap-3 text-sm">
      <span className="text-muted-foreground">Committed changes in {ns} · newest first</span>
      <select aria-label="Filter activity" className="rounded-md border bg-background px-2 py-1.5" value={action} onChange={e=>{setAction(e.target.value);setPages([]);}}>
        <option value="">All events</option>
        {Object.entries(labels).map(([k,v])=><option key={k} value={k}>{v}</option>)}
      </select>
    </div>
    {events.isLoading && <p>Loading activity…</p>}
    {events.error && <p role="alert">{events.error.message}</p>}
    {events.data?.events.length===0 && <p className="py-6 text-center text-sm text-muted-foreground">No matching changes yet.</p>}
    <div className="mt-3 divide-y">
      {events.data?.events.map(e=><details key={e.id} className="py-3 text-sm">
        <summary className="cursor-pointer">
          <span className="font-medium">{labels[e.action] ?? e.action}</span>
          <time className="float-right text-xs text-muted-foreground" dateTime={e.at}>{new Date(e.at).toLocaleString()}</time>
          <span className="ml-3 text-xs text-muted-foreground">Actor {e.actor.slice(0,8)}</span>
        </summary>
        <div className="mt-2 space-y-1 rounded-md bg-muted/50 p-3 text-xs">
          <p>Actor key · {e.actor}</p>{e.target && <p>Target · {e.target}</p>}
          {Object.entries(e.details).map(([k,v])=><p className="break-words" key={k}>{k.replace(/_/g," ")} · {typeof v==="object" ? JSON.stringify(v) : String(v)}</p>)}
        </div>
      </details>)}
    </div>
    {(before || events.data?.next) && <div className="mt-3 flex justify-between">
      <Button size="sm" variant="outline" disabled={!before} onClick={()=>setPages(pages.slice(0,-1))}>Newer</Button>
      <Button size="sm" variant="outline" disabled={!events.data?.next} onClick={()=>events.data?.next && setPages([...pages,events.data.next])}>Older</Button>
    </div>}
  </SectionCard>;
}

type Count = {queue:string;workflow_type:string;status:string;count:number};
export function Monitor({who}:{who:WhoAmI}) {
  const enabled=who.role==="viewer" || !!who.policy?.permissions.includes("metadata");
  const result=useQuery({queryKey:["metadata",who.namespace,who.role],enabled,refetchInterval:15000,
    queryFn:()=>api.get<{counts:Count[]}>(nsPath(who.namespace,"/metadata"))});
  const rows=result.data?.counts ?? [];
  const total=rows.reduce((n,row)=>n+row.count,0);
  return <main className="min-h-screen bg-background text-foreground">
    <div className="mx-auto max-w-4xl space-y-6 px-6 py-12">
      <header className="flex items-center justify-between">
        <div><p className="text-sm text-muted-foreground">Sutra · {who.namespace} · {who.role}</p>
          <h1 className="font-display text-2xl font-semibold">Workflow monitor</h1></div>
        <Button variant="outline" onClick={logout}><LogOut size={16}/>Sign out</Button>
      </header>
      {!enabled ? <p>This key is for API operations only. Monitoring requires the metadata permission.</p> :
        <SectionCard title="Recent runs" actions={<Button variant="outline" size="sm" onClick={()=>void result.refetch()}><RefreshCw size={14}/>Refresh</Button>}>
          <p className="mb-4 text-sm text-muted-foreground">Up to 500 matching runs, refreshed every 15 seconds. Workflow contents are hidden.</p>
          {result.isLoading && <p>Loading counts…</p>}
          {result.error && <p role="alert">{result.error.message}</p>}
          {result.data && !total && <p>No matching runs yet.</p>}
          {total>0 && <div className="overflow-auto"><table className="w-full text-left text-sm">
            <thead className="text-muted-foreground"><tr>{["Queue","Workflow type","Status","Runs"].map(h=><th className="pb-3" key={h}>{h}</th>)}</tr></thead>
            <tbody>{rows.map(r=><tr className="border-t" key={JSON.stringify(r)}>
              <td className="py-3">{r.queue}</td><td>{r.workflow_type}</td><td>{r.status}</td>
              <td className="flex items-center gap-2 py-3 tabular-nums"><span className="w-8">{r.count}</span>
                <span className="h-2 w-24 rounded bg-muted"><span className="block h-full rounded bg-primary" style={{width:(100*r.count/total)+"%"}}/></span></td>
            </tr>)}</tbody>
          </table></div>}
        </SectionCard>}
      <p className="flex items-center gap-2 text-xs text-muted-foreground"><Activity size={14}/>Restricted access · {who.name}</p>
    </div>
  </main>
}
