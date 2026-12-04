import {useEffect, useState} from "react";
import {apiClient,pluginPath} from "../api/client";
import {useT} from "../i18n";
import type {AccountPool} from "../types";
type Account = {id:string; provider:string; models:string[] | null};

export default function AccountPoolField({value,onChange}:{value: AccountPool; onChange:(value:AccountPool)=>void}) {
  const t=useT();
  const [accounts,setAccounts]=useState<Account[] | null>(null);
  const [failed,setFailed]=useState(false);
  useEffect(()=>{
    let mounted=true;
    apiClient().get<{accounts:Account[]}>(pluginPath("/accounts"))
      .then(({data})=>{if(mounted) setAccounts(data.accounts);})
      .catch(()=>{if(mounted) setFailed(true);});
    return ()=>{mounted=false;};
  },[]);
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
      <span>{a.id}</span><small>{a.provider} · {(a.models??[]).length}</small>
    </label>)}
    {missing.map(id=><label key={id} className="pool-choice"><input type="checkbox" checked onChange={()=>toggle(id,false)}/><span>{id}</span><small>{t("pool.unavailable")}</small></label>)}</div>}
    {accounts && <details><summary>{t("pool.models")} ({modelIDs.length})</summary><div className="pool-models">{modelIDs.map(id=><code key={id}>{id}</code>)}</div></details>}
  </fieldset>;
}
