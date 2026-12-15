import { useEffect, useState, type ReactNode } from "react";
import AccountPoolField, {type Account} from "./AccountPoolField";
import type { KeyPublic, KeyAliasRef, AliasMapping, AccountPool } from "../types";
import { getPriceTable, type PriceTable as Hints } from "../store/modelPrices";
import { fetchAliases } from "../api/mappings";
import PriceTable, {isCustom, priceRows,hasPrice} from "./PriceTable";
import { useT } from "../i18n";

export interface KeyFormValues {
  account_pool: AccountPool;
  id: string;
  name: string;
  enabled: boolean;
  rpm: number;
  aliases: KeyAliasRef[];
  daily_limit_usd: number;
  weekly_limit_usd: number;
  allow_models_endpoint?: boolean;
}

interface Props {
  initial?: KeyPublic;
  idReadOnly?: boolean;
  submitLabel: string;
  onSubmit: (v: KeyFormValues) => Promise<void>;
  onCancel: () => void;
  // top-level error to render
  error?: string;
  // route path for the standalone model-picker page (e.g. "/keys/new/models").
  // When set, the desktop form renders a chip box + "add model" button that
  // navigates here with the current models as router state. The picker page
  // navigates back with state.pickedModels, which the parent merges into
  // `initial` before re-rendering this form.
  pickPath?: string;
  // extra-danger button config for the footer (edit mode). When provided,
  // renders a danger-outline button on the far right of the footer.
  dangerLabel?: string;
  onDanger?: () => void;
}

function parseNum(value: string): number {
  const n = parseFloat(value);
  return Number.isFinite(n) ? n : 0;
}

export default function KeyForm({
  initial,
  idReadOnly,
  submitLabel,
  onSubmit,
  onCancel,
  error,
  dangerLabel,
  onDanger,
}: Props) {
  const [pool,setPool] = useState<AccountPool>(initial?.account_pool ?? {all:true});
  const [id, setId] = useState(initial?.id ?? "");
  const [name, setName] = useState(initial?.name ?? "");
  const [enabled, setEnabled] = useState(initial?.enabled ?? true);
  const [rpm, setRpm] = useState(initial?.rpm ?? 0);
  const [dailyLimit, setDailyLimit] = useState(initial?.daily_limit_usd ?? 0);
  const [weeklyLimit, setWeeklyLimit] = useState(initial?.weekly_limit_usd ?? 0);
  const [allowModels, setAllowModels] = useState<boolean>(initial ? !!initial.allow_models_endpoint : true);
  const t = useT();

  const [accounts,setAccounts] = useState<Account[] | null>(null);
  const [aliases,setAliases] = useState<AliasMapping[] | null>(null);
  const [refs,setRefs] = useState<KeyAliasRef[]>(initial?.aliases??[]);
  const [hints,setHints] = useState<Hints | null>(null);
  const [busy,setBusy] = useState(false);
  const [localErr,setLocalErr] = useState("");
  const [loadFailed,setLoadFailed] = useState(false);
  useEffect(()=>{
    let active=true;
    void fetchAliases().then(list=>{if(active)setAliases(list);}).catch(()=>{if(active)setLoadFailed(true);});
    void getPriceTable().then(table=>{if(active)setHints(table);});
    return ()=>{active=false;};
  },[]);
  const selected = new Set(pool.ids);
  const allowed = (accounts??[]).filter(a=>pool.all || selected.has(a.id));
  const visibleModels = priceRows(aliases??[],allowed,refs);
  const customAliases = (aliases??[]).filter(isCustom);
  const wasLinked = new Set((initial?.aliases??[]).map(r=>r.alias.toLowerCase()));
  const customNames = new Set(customAliases.map(a=>a.alias.toLowerCase()));
  const selectedRef = (alias:string)=>refs.some(r=>r.alias.toLowerCase()===alias.toLowerCase());
  const toggleAlias = (alias:string)=>setRefs(selectedRef(alias)
    ? refs.filter(r=>r.alias.toLowerCase()!==alias.toLowerCase()) : [...refs,{alias}]);
  // Price edits are sparse. A reset removes the override, never an existing
  // routing reference. Inheriting native models require no saved ref.
  const changes = refs.filter(r=>hasPrice(r)||wasLinked.has(r.alias.toLowerCase())||customNames.has(r.alias.toLowerCase()));

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setLocalErr("");
    if (!id.trim()) {
      setLocalErr(t("keyForm.idRequired"));
      return;
    }
    setBusy(true);
    try {
      await onSubmit({
        account_pool: pool,
        id: id.trim(),
        name: name.trim(),
        enabled,
        rpm,
        aliases: changes,
        daily_limit_usd: dailyLimit,
        weekly_limit_usd: weeklyLimit,
        allow_models_endpoint: allowModels,
      });
    } catch (err) {
      const e = err as { response?: { data?: { error?: { message?: string } } }; message?: string };
      setLocalErr(e.response?.data?.error?.message ?? e.message ?? t("keyForm.submitFailed"));
    } finally {
      setBusy(false);
    }
  };

  const section = (title: string, children: ReactNode) => (
    <section className="kf-section mobile-only">
      <div className="section-label">{title}</div>
      <div className="kf-section-card">{children}</div>
    </section>
  );

  return (
    <form className="card key-form" onSubmit={submit}>
      <AccountPoolField value={pool} onChange={setPool} onAccounts={setAccounts} />
      <div className="mobile-only kf-sections">
        {section(t("keyForm.mobile.sectionBasic"), (
          <>
            <div className="form-row">
              <label>{t("keyForm.idLabel")}</label>
              <input
                className={"input" + (idReadOnly ? " mono" : "")}
                value={id}
                onChange={(e) => setId(e.target.value)}
                readOnly={idReadOnly}
                placeholder={t("keyForm.idPlaceholder")}
                autoFocus={!idReadOnly}
              />
            </div>
            <div className="form-row">
              <label>{t("keyForm.nameLabel")}</label>
              <input
                className="input"
                value={name}
                onChange={(e) => setName(e.target.value)}
                placeholder={t("keyForm.namePlaceholder")}
              />
            </div>
            <div className="form-row kf-switch-row">
              <label className="switch">
                <input type="checkbox" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} />
                <span className="track"><span className="thumb" /></span>
                <span>{t("keyForm.enableKey")}</span>
              </label>
            </div>
            <div className="form-row">
              <label>{t("keyForm.rpmLabel")}</label>
              <input
                className="input"
                type="number"
                min={0}
                value={rpm}
                onChange={(e) => setRpm(parseInt(e.target.value || "0", 10) || 0)}
              />
            </div>
          </>
        ))}
        {section(t("keyForm.mobile.sectionLimits"), (
          <>
            <div className="form-row">
              <label>{t("keyForm.dailyLimitLabel")}</label>
              <input
                className="input"
                type="number"
                min={0}
                step="0.01"
                value={dailyLimit}
                onChange={(e) => setDailyLimit(parseNum(e.target.value))}
              />
            </div>
            <div className="form-row">
              <label>{t("keyForm.weeklyLimitLabel")}</label>
              <input
                className="input"
                type="number"
                min={0}
                step="0.01"
                value={weeklyLimit}
                onChange={(e) => setWeeklyLimit(parseNum(e.target.value))}
              />
            </div>
          </>
        ))}
        {section(t("keyForm.mobile.sectionAccess"), (
          <>
            <label className="switch kf-access-switch" title={t("keyForm.allowModelsTitle")}>
              <input type="checkbox" checked={allowModels} onChange={(e) => setAllowModels(e.target.checked)} />
              <span className="track"><span className="thumb" /></span>
              <span>{t("keyForm.allowModelsLabel")}</span>
            </label>
            <p className="muted kf-hint">{t("keyForm.allowModelsHint")}</p>
          </>
        ))}
      </div>

      <div className="mobile-hidden">
      <div className="row2">
        <div className="form-row">
          <label>{t("keyForm.idLabel")}</label>
          <input
            className="input"
            value={id}
            onChange={(e) => setId(e.target.value)}
            readOnly={idReadOnly}
            placeholder={t("keyForm.idPlaceholder")}
            autoFocus={!idReadOnly}
          />
        </div>
        <div className="form-row">
          <label>{t("keyForm.nameLabel")}</label>
          <input
            className="input"
            value={name}
            onChange={(e) => setName(e.target.value)}
            placeholder={t("keyForm.namePlaceholder")}
          />
        </div>
      </div>
      <div className="row2">
        <div className="form-row">
          <label>{t("keyForm.rpmLabel")}</label>
          <input
            className="input"
            type="number"
            min={0}
            value={rpm}
            onChange={(e) => setRpm(parseInt(e.target.value || "0", 10) || 0)}
          />
        </div>
        <div className="form-row">
          <label>{t("keyForm.statusLabel")}</label>
          <label className="switch">
            <input
              type="checkbox"
              checked={enabled}
              onChange={(e) => setEnabled(e.target.checked)}
            />
            <span className="track"><span className="thumb" /></span>
            <span>{t("keyForm.enableKey")}</span>
          </label>
        </div>
      </div>

      <div className="row2">
        <div className="form-row">
          <label>{t("keyForm.dailyLimitLabel")}</label>
          <input
            className="input"
            type="number"
            min={0}
            step="0.01"
            value={dailyLimit}
            onChange={(e) => setDailyLimit(parseNum(e.target.value))}
          />
        </div>
        <div className="form-row">
          <label>{t("keyForm.weeklyLimitLabel")}</label>
          <input
            className="input"
            type="number"
            min={0}
            step="0.01"
            value={weeklyLimit}
            onChange={(e) => setWeeklyLimit(parseNum(e.target.value))}
          />
        </div>
      </div>

      <div className="form-row">
        <label className="switch" title={t("keyForm.allowModelsTitle")}>
          <input
            type="checkbox"
            checked={allowModels}
            onChange={(e) => setAllowModels(e.target.checked)}
          />
          <span className="track"><span className="thumb" /></span>
          <span>{t("keyForm.allowModelsLabel")}</span>
        </label>
        <span className="muted" style={{ fontSize: "0.85em", marginLeft: 8 }}>
          {t("keyForm.allowModelsHint")}
        </span>
      </div>

      </div>
      {customAliases.length>0 && <div className="form-row kf-alias-pick">
        <label>{t("rates.aliases")}</label>
        <div className="kf-alias-chips">
          {customAliases.map(a=><button type="button" key={a.alias}
            className={"kf-alias-chip"+(selectedRef(a.alias)?" selected":"")}
            onClick={()=>toggleAlias(a.alias)} title={a.targets.map(t=>t.provider+" · "+t.target_model).join("\n")}>
            {a.alias}
          </button>)}
        </div>
      </div>}
      <section className="key-rates">
        <h3>{t("rates.keyTitle")}</h3>
        <p>{t("rates.keyHint")}</p>
        <p className="muted">{t("rates.unit")}</p>
        {loadFailed ? <p role="alert" className="error">{t("rates.error")}</p>
          : aliases && accounts && <PriceTable rows={visibleModels} edits={refs} hints={hints} onChange={setRefs}/>}
      </section>

      {(localErr || error) && <div className="error">{localErr || error}</div>}

      <div className="actions fp-foot">
        <button className="btn primary" type="submit" disabled={busy}>
          {busy ? t("keyForm.submitting") : submitLabel}
        </button>
        <button className="btn" type="button" onClick={onCancel}>{t("keyForm.cancel")}</button>
        {dangerLabel && onDanger && (
          <span className="fp-foot-right">
            <button type="button" className="btn danger-outline" onClick={onDanger}>{dangerLabel}</button>
          </span>
        )}
      </div>
    </form>
  );
}
