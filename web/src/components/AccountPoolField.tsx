import {useEffect, useState} from "react";
import {apiClient,pluginPath} from "../api/client";
import {useT} from "../i18n";
import type {AccountPool} from "../types";
export type Account = {id:string; auth_index?:string; provider:string; models:string[] | null};
type Credential = {id?:string; name?:string; email?:string; project_id?:string};
type Connection = {name?:string; keys?:{auth_index?:string}[]};
const text = (v:unknown) => typeof v === "string" ? v.trim() : "";

// Use only the management panel's identity fields. Never display "account"
// (can contain a secret), or try to infer an email from a filename.
async function accountNames(accounts:Account[]) {
  const client=apiClient();
  const options={timeout:5000, validateStatus:()=>true};
  const names=new Map<string,string>();
  const apiNames=new Map<string,string>();
  const apiAccounts=accounts.filter(a=>a.id.startsWith("codex:apikey:") && a.auth_index);
  await Promise.allSettled([
    client.get<{files:Credential[]}>("/v8/management/credentials",options).then(({data,status})=>{
      if(status!==200 || !Array.isArray(data.files)) return;
      for(const file of data.files) {
        const name=text(file.email)||text(file.project_id);
        const id=file.id||file.name;
        if(id && name) names.set(id,name);
      }
    }),
    // Only named Codex API connections need a second lookup. Keep no key
    // material in component state. Join by the host index, never list order.
    apiAccounts.length && client.get<Connection[]>("/v8/management/config/api-keys/codex",options).then(({data,status})=>{
      if(status!==200 || !Array.isArray(data)) return;
      for(const group of data) {
        const name=text(group.name);
        if(!name || /^sk-/i.test(name)) continue;
        for(const key of group.keys??[]) if(key.auth_index) apiNames.set(key.auth_index,name);
      }
    }),
  ]);
  for(const a of apiAccounts) {
    const name=apiNames.get(a.auth_index??"");
    if(name) names.set(a.id,name);
  }
  const peers=new Map<string,string[]>();
  for(const a of accounts) {
    const name=names.get(a.id);
    if(!name) continue;
    const group=a.provider+"\n"+name;
    if(!peers.has(group)) peers.set(group,[]);
    peers.get(group)!.push(a.id);
  }
  for(const ids of peers.values()) if(ids.length>1)
    ids.forEach((id,i)=>names.set(id,names.get(id)+" · "+(i+1)+"/"+ids.length));
  return names;
}

function unnamed(id:string) {
  return (id.includes(":apikey:") ? "API Key" : "OAuth")+" …"+id.replace(/\.json$/i,"").slice(-5);
}

export default function AccountPoolField({value,onChange,onAccounts}:{value: AccountPool; onChange:(value:AccountPool)=>void; onAccounts:(rows:Account[])=>void}) {
  const t=useT();
  const [accounts,setAccounts]=useState<Account[] | null>(null);
  const [names,setNames]=useState<Map<string,string> | null>(null);
  const [failed,setFailed]=useState(false);
  useEffect(()=>{
    let mounted=true;
    apiClient().get<{accounts:Account[]}>(pluginPath("/accounts"))
      .then(({data})=>{
        if(!mounted) return;
        setAccounts(data.accounts);
        onAccounts(data.accounts);
        void accountNames(data.accounts).then(labels=>{if(mounted) setNames(labels);});
      })
      .catch(()=>{if(mounted) setFailed(true);});
    return ()=>{mounted=false;};
  },[onAccounts]);
  const selected=new Set(value.ids);
  const modelIDs=Array.from(new Set((accounts??[]).filter(a=>value.all || selected.has(a.id)).flatMap(a=>a.models??[]))).sort();
  const missing=Array.from(selected).filter(id=>accounts && !accounts.some(a=>a.id===id));
  const toggle=(id:string,on:boolean)=>{
    const ids=value.all ? new Set((accounts??[]).map(a=>a.id)) : new Set(selected);
    if(on) ids.add(id); else ids.delete(id);
    onChange({all:false,ids:Array.from(ids)});
  };
  return <fieldset className="account-pool">
    <legend>{t("pool.title")}</legend>
    <label className="pool-choice"><input type="checkbox" checked={value.all}
      disabled={!accounts} onChange={e=>onChange(e.target.checked ? {all:true} : {all:false,ids:[]})}/>{t("pool.all")}</label>
    {failed && <p role="alert">{t("pool.failed")}</p>}
    {!failed && !accounts && <p>{t("pool.loading")}</p>}
    {accounts && <div className="pool-rows">{accounts.map(a=><label key={a.id} className="pool-choice">
      <input type="checkbox" checked={value.all || selected.has(a.id)} onChange={e=>toggle(a.id,e.target.checked)}/>
      <span>{names ? names.get(a.id)||unnamed(a.id) : t("pool.loading")}</span><small>{a.provider} · {(a.models??[]).length}</small>
    </label>)}
    {missing.map(id=><label key={id} className="pool-choice"><input type="checkbox" checked onChange={()=>toggle(id,false)}/><span>{names?.get(id)||unnamed(id)}</span><small>{t("pool.unavailable")}</small></label>)}</div>}
    {accounts && <details><summary>{t("pool.models")} ({modelIDs.length})</summary><div className="pool-models">{modelIDs.map(id=><code key={id}>{id}</code>)}</div></details>}
  </fieldset>;
}
