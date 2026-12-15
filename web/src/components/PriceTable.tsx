import { useState } from "react";
import type { Account } from "./AccountPoolField";
import type { AliasMapping, KeyAliasRef } from "../types";
import { useT } from "../i18n";
import { lookupPrice, type PriceTable as Hints } from "../store/modelPrices";

const fields = ["input_price_per_million", "output_price_per_million", "cache_read_price_per_million", "per_call_usd"] as const;
const labels = ["colInput", "colOutput", "colCacheRead", "colPerCall"];
const lower = (name: string) => name.toLowerCase();
export const isCustom = (a: AliasMapping) => a.targets.some(t => lower(t.target_model) !== lower(a.alias));
export const hasPrice = (r: KeyAliasRef) => !!r.billing_mode || fields.some(k => r[k] != null);
const pending = (a: AliasMapping) => a.billing_mode === "per_call" ? !a.per_call_usd : !fields.slice(0,3).some(k => a[k]);

// Merge by public model name, the same unit as the usage ledger. Never add a
// calculated row to a key's saved refs just because its account was selected.
export function priceRows(aliases: AliasMapping[], accounts: Account[], keyRefs?: KeyAliasRef[]) {
  const rows = new Map<string, AliasMapping>();
  const registered = new Map<string, Set<string>>();
  for (const a of accounts) {
    for (const model of a.models ?? []) {
      const name = lower(model);
      if (!registered.has(name)) registered.set(name, new Set());
      registered.get(name)!.add(a.provider);
      if (!rows.has(name)) rows.set(name, {alias:model, targets:[], dispatch:"round-robin", billing_mode:"tokens"});
      const row = rows.get(name)!;
      if (!row.targets.some(t=>t.provider===a.provider)) row.targets.push({provider:a.provider, target_model:model});
    }
  }
  const selected = new Set(keyRefs?.map(r=>lower(r.alias)));
  for (const a of aliases) {
    const name = lower(a.alias);
    if (!keyRefs) { rows.set(name, a); continue; }
    const targets = a.targets.filter(t=>registered.get(lower(t.target_model))?.has(t.provider));
    if (targets.length && (!isCustom(a) || selected.has(name))) rows.set(name, {...a,targets});
  }
  return [...rows.values()].sort((a,b)=>a.alias.localeCompare(b.alias));
}

interface Props {
  rows: AliasMapping[];
  edits: KeyAliasRef[];
  onChange: (next: KeyAliasRef[]) => void;
  global?: boolean;
  hints?: Hints | null;
  disabled?: boolean;
}

export default function PriceTable({rows, edits, onChange, global=false, hints, disabled}: Props) {
  const t=useT();
  const [search,setSearch]=useState("");
  const [filtered,setFiltered]=useState(false);
  const byName=new Map(edits.map(r=>[lower(r.alias),r]));
  const changed=(a: AliasMapping)=>hasPrice(byName.get(lower(a.alias)) ?? {alias:a.alias});
  const subset=rows.filter(global ? pending : changed);
  const overridden=new Set(subset.map(a=>lower(a.alias)));
  const visible=(filtered ? subset : rows).filter(a=>lower(a.alias+" "+a.targets.map(t=>t.provider).join(" ")).includes(lower(search.trim())));
  function change(a: AliasMapping, patch?:Partial<KeyAliasRef>) {
    const name=lower(a.alias);
    const ref=byName.get(name);
    const next=edits.filter(r=>lower(r.alias)!==name);
    if (patch) next.push({...ref, alias:a.alias, ...patch});
    else if (!global && ref) next.push({alias:a.alias});
    onChange(next);
  }

  return <div className="rate-table">
    <div className="rate-filters">
      <input type="search" className="input" aria-label={t("rates.search")} placeholder={t("rates.search")} value={search} onChange={e=>setSearch(e.target.value)}/>
      <button type="button" className="btn sm" aria-pressed={!filtered} onClick={()=>setFiltered(false)}>{t("rates.all")} · {rows.length}</button>
      <button type="button" className="btn sm" aria-pressed={filtered} onClick={()=>setFiltered(true)}>{t(global?"rates.pending":"rates.custom")} · {subset.length}</button>
      {!global && subset.length>1 && <button type="button" className="btn sm" onClick={()=>{
        onChange(edits.map(r=>overridden.has(lower(r.alias)) ? {alias:r.alias} : r));
        setFiltered(false);
      }}>{t("rates.resetAll")} ({subset.length})</button>}
    </div>
    <div className="rate-list">
      <div className="rate-line rate-head" aria-hidden="true">
        <span>{t("rates.model")}</span><span>{t("keyForm.colBillingMode")}</span>
        {labels.slice(0,3).map(k=><span key={k}>{t("keyForm."+k)}</span>)}<span>{t("rates.source")}</span>
      </div>
      {!visible.length && <p className="muted rate-empty">{t("rates.empty")}</p>}
      {visible.map(a=>{
        const name=lower(a.alias);
        const ref=byName.get(name);
        const mode=ref?.billing_mode??a.billing_mode??"tokens";
        const edited=changed(a);
        const hint=hints && a.targets.length===1 && mode==="tokens" ? lookupPrice(hints,a.targets[0].target_model) : null;
        const input=(i:number)=>{
          const k=fields[i];
          const title=t("keyForm."+labels[i]);
          const v=ref?.[k]??a[k]??0;
          return <label className={"rate-cell"+(i===3?" rate-fixed":"")} key={k}>
            <span>{title}</span>
            <input className={"input"+(ref?.[k]!=null?" rate-edited":"")} type="number" min="0" step="any"
              aria-label={a.alias+" "+title} disabled={disabled} value={Number(v.toPrecision(14))}
              onFocus={e=>e.target.select()}
              onChange={e=>change(a,{[k]:e.target.value===""?0:e.target.valueAsNumber})}/>
          </label>;
        };
        return <div className="rate-line" key={name}>
          <div className="rate-model"><strong>{a.alias}</strong><small>{[...new Set(a.targets.map(t=>t.provider))].join(" · ")}</small></div>
          <select disabled={disabled} className={"input"+(ref?.billing_mode?" rate-edited":"")} aria-label={a.alias+" "+t("keyForm.colBillingMode")}
            value={mode} onChange={e=>change(a,{billing_mode:e.target.value==="per_call"?"per_call":"tokens"})}>
            <option value="tokens">{t("keyForm.billingTokens")}</option>
            <option value="per_call">{t("keyForm.billingPerCall")}</option>
          </select>
          {mode==="per_call" ? input(3) : [0,1,2].map(input)}
          <div className="rate-state">
            {edited ? <><b>{t(global?"rates.changed":"rates.custom")}</b>
              <button type="button" disabled={disabled} onClick={()=>change(a)}>{t(global?"rates.undo":"rates.reset")}</button></>
              : <span className={pending(a)?"rate-pending":""}>{t(pending(a)?"rates.pending":global?"rates.shared":"rates.inherit")}</span>}
            {hint && <button type="button" title={t("keyForm.recommendTitle")} onClick={()=>change(a,hint)}>{t("keyForm.recommend")}</button>}
          </div>
          {mode==="per_call" && <small className="muted rate-note">{t("keyForm.perCallImageWarn")}</small>}
        </div>;
      })}
    </div>
  </div>;
}
