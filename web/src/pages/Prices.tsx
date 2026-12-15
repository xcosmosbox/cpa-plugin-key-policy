import {useEffect, useState} from "react";
import {apiClient,pluginPath} from "../api/client";
import {fetchAliases} from "../api/mappings";
import PriceTable, {priceRows} from "../components/PriceTable";
import type {Account} from "../components/AccountPoolField";
import type {AliasMapping,KeyAliasRef} from "../types";
import {useT} from "../i18n";
import {MobileTabBar} from "./KeyList";

export default function Prices() {
  const t=useT();
  const [aliases,setAliases]=useState<AliasMapping[]|null>(null);
  const [accounts,setAccounts]=useState<Account[]>([]);
  const [edits,setEdits]=useState<KeyAliasRef[]>([]);
  const [busy,setBusy]=useState(false);
  const [notice,setNotice]=useState("");
  useEffect(()=>{
    let active=true;
    const accounts=apiClient().get<{accounts:Account[]}>(pluginPath("/accounts"));
    void Promise.allSettled([fetchAliases(),accounts]).then(([prices,live])=>{
      if (!active) return;
      if (prices.status==="rejected") {setNotice("rates.error");return;}
      setAliases(prices.value);
      if (live.status==="fulfilled") setAccounts(live.value.data.accounts??[]);
      else setNotice("rates.offline");
    });
    return ()=>{active=false;};
  },[]);

  const save=async()=>{
    if (busy || !edits.length) return;
    setBusy(true);
    try {
      const {data}=await apiClient().patch<{aliases:AliasMapping[]}>(pluginPath("/prices"),{prices:edits});
      setAliases(data.aliases);
      setEdits([]);
      setNotice("rates.saved");
    } catch {setNotice("rates.failed");}
    finally {setBusy(false);}
  };

  return <div className="rates-page">
    <div className="rates-toolbar">
      <h1>{t("rates.title")}</h1>
      <button type="button" className="btn primary" disabled={!edits.length||busy} onClick={save}>
        {t("rates.save")}{edits.length>0 && " ("+edits.length+")"}
      </button>
    </div>
    <p>{t("rates.intro")}</p><p className="muted">{t("rates.unit")}</p>
    {notice && <p role="status" className={notice==="rates.saved"?"rate-ok":"error"}>{t(notice)}</p>}
    {aliases ? <PriceTable global rows={priceRows(aliases,accounts)} edits={edits} disabled={busy}
      onChange={next=>{setEdits(next);if(notice!=="rates.offline")setNotice("");}}/>
      : !notice && <p className="muted">{t("keys.loading")}</p>}
    <MobileTabBar active="prices"/>
  </div>;
}
