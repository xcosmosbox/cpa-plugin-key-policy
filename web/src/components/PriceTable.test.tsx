import {act} from "react";
import {createRoot} from "react-dom/client";
import {afterEach,beforeEach,expect,it,vi} from "vitest";
import {MemoryRouter} from "react-router-dom";
import {setLocale} from "../i18n";
import type {AliasMapping,KeyPublic} from "../types";
import KeyForm from "./KeyForm";
import Prices from "../pages/Prices";
import {priceRows} from "./PriceTable";

const accounts=[{id:"a",provider:"codex",models:["core","fresh"]},{id:"b",provider:"codex",models:["core","private"]}];
const defaults:AliasMapping[]=[{alias:"core",dispatch:"priority",targets:[{provider:"codex",target_model:"core"}],
  billing_mode:"tokens",input_price_per_million:1.5,output_price_per_million:7.5,cache_read_price_per_million:0.075}];
const save=vi.fn(async (_url:string,_body:unknown)=>({data:{aliases:defaults}}));
vi.mock("../api/mappings",()=>({fetchAliases:async()=>defaults}));
vi.mock("../api/client",()=>({pluginPath:(s:string)=>s,apiClient:()=>({
  get:async (path:string)=>({status:200,data:path==="/accounts"?{accounts}:{files:[]}}),patch:save,
})}));
vi.mock("../store/modelPrices",()=>({getPriceTable:async()=>null}));
const submit=vi.fn(async(_values:unknown)=>{});
let container:HTMLDivElement;
let root:ReturnType<typeof createRoot>;
beforeEach(()=>{
  Object.assign(globalThis,{IS_REACT_ACT_ENVIRONMENT:true});
  setLocale("zh-CN");
  container=document.createElement("div");
  document.body.appendChild(container);
  root=createRoot(container);
  vi.clearAllMocks();
});
afterEach(()=>{act(()=>root.unmount());container.remove();});
function number(i:number){return container.querySelectorAll<HTMLInputElement>(".rate-line input")[i];}
function input(el:HTMLInputElement,value:string){
  act(()=>{
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype,"value")!.set!.call(el,value);
    el.dispatchEvent(new Event("input",{bubbles:true}));
  });
}
async function form(initial?:KeyPublic) {
  await act(async()=>root.render(<KeyForm initial={initial} submitLabel="Save" onSubmit={submit} onCancel={()=>{}}/>));
}
async function click(selector:string) {
  await act(async()=>container.querySelector<HTMLButtonElement>(selector)!.click());
}
it("deduplicates native names and limits per-key prices to the pool",()=>{
  expect(priceRows(defaults,accounts).map(r=>r.alias)).toEqual(["core","fresh","private"]);
  expect(priceRows(defaults,[accounts[0]],[]).map(r=>r.alias)).toEqual(["core","fresh"]);
});
it("new key preview and save keep inherited rows dynamic",async()=>{
  await form();
  expect(number(2).value).toBe("0.075");
  input(container.querySelector<HTMLInputElement>(".key-form .row2 input.input")!,"fresh-key");
  await click(".pool-rows label:nth-child(2) input");
  expect(container.querySelector(".rate-list")!.textContent).not.toContain("private");
  await click("button[type=submit]");
  expect(submit.mock.calls[0][0]).toMatchObject({id:"fresh-key",account_pool:{all:false,ids:["a"]},aliases:[]});
  input(number(1),"0");
  await click("button[type=submit]");
  expect(submit.mock.calls[1][0]).toMatchObject({aliases:[{alias:"core",output_price_per_million:0}]});
});
it("reset removes price overrides without losing existing alias refs",async()=>{
  await form({id:"old",aliases:[{alias:"core",output_price_per_million:4}],models:[],enabled:true,
    name:"old",key_preview:"",rpm:0,daily_limit_usd:0,weekly_limit_usd:0,
    usage:{daily_usd:0,weekly_usd:0,daily_limit_usd:0,weekly_limit_usd:0}});
  expect(number(1).value).toBe("4");
  await click(".rate-state button");
  expect(number(1).value).toBe("7.5");
  await click("button[type=submit]");
  expect(submit.mock.calls[0][0]).toMatchObject({aliases:[{alias:"core"}]});
});
it("saves only the edited fields in the shared table, including fractional cache prices",async()=>{
  await act(async()=>root.render(<MemoryRouter><Prices/></MemoryRouter>));
  input(number(2),"0.0125");
  await click(".rates-toolbar button");
  expect(save).toHaveBeenCalledWith("/prices",{prices:[{alias:"core",cache_read_price_per_million:0.0125}]});
  expect(container.querySelector('[role="status"]')?.textContent).toContain("已保存");
});
