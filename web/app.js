"use strict";
const $ = id => document.getElementById(id);
const tab = crypto.getRandomValues(new Uint32Array(4)).join("-");
const dates = new Intl.DateTimeFormat(undefined, {dateStyle:"medium"});
let folder = ".", files = [], sortKey = "Name", direction = 1, sequence = 0, active = false;
function icon(id) {
  const svg = document.createElementNS("http://www.w3.org/2000/svg","svg");
  const use = document.createElementNS(svg.namespaceURI,"use");
  use.setAttribute("href","#"+id);
  svg.setAttribute("aria-hidden","true");
  svg.append(use);
  return svg;
}
function el(tag, text, cls) {
  const n = document.createElement(tag);
  if (text) n.textContent = text;
  if (cls) n.className = cls;
  return n;
}
function bytes(n) {
  for (const unit of ["B","KiB","MiB","GiB","TiB","PiB"]) {
    if (n < 1024) return Number(n.toFixed(2))+" "+unit;
    n /= 1024;
  }
  return "Large file";
}
function status(online) {
  $("status").textContent = online ? "Connected" : "Disconnected";
  $("status").classList.toggle("online", online);
}
function fail(text) {
  active = false;
  status(false);
  $("library").hidden = true;
  $("message").hidden = false;
  $("message").textContent = text;
}
function expired() {
  fail("Open the latest private link from your host to access these files.");
}
async function heartbeat() {
  if (!active) return;
  const request = sequence;
  const params = new URLSearchParams({dir:folder, tab, bg:document.hidden?"1":"0"});
  try {
    const res = await fetch("/view?"+params);
    if (request!==sequence) return;
    if (res.status===401) return expired();
    if (active) status(res.ok);
  } catch {status(false)}
}
function render() {
  const query = $("filter").value.trim().toLowerCase();
  const rows = files.filter(f => f.Name.toLowerCase().includes(query));
  rows.sort((a,b) => Number(b.Dir)-Number(a.Dir) || direction * (sortKey==="Name"
    ? a.Name.localeCompare(b.Name,undefined,{numeric:true}) : a[sortKey]-b[sortKey]));
  const dirs = rows.filter(f=>f.Dir).length, count = rows.length-dirs;
  $("summary").textContent = dirs+" folder"+(dirs===1?"":"s")+"   ·   "+count+" file"+(count===1?"":"s")+"   ·   "+bytes(rows.reduce((n,f)=>n+(f.Dir?0:f.Size),0));
  const frag = document.createDocumentFragment();
  for (const f of rows) {
    const full = folder==="." ? f.Name : folder+"/"+f.Name;
    const row = el("div","","row");
    const name = el(f.Dir?"button":"div","","name");
    const type = f.Dir?"folder":/\.(rar|tar|gz|7z|zip|xz)$/i.test(f.Name)?"archive":"file";
    const img = el("span","","icon "+type);
    img.append(icon(type));
    name.append(img,el("bdi",f.Name));
    const action = el(f.Dir?"button":"a","","action");
    const label = f.Dir?"Open":"Download";
    action.setAttribute("aria-label",label+" "+f.Name);
    action.append(icon(f.Dir?"arrow":"download"),el("span",label));
    if (f.Dir) {
      action.onclick = name.onclick = () => navigate(full,true);
    } else {
      action.href = "/file/"+full.split("/").map(encodeURIComponent).join("/")+"?v="+f.Version;
      action.download = f.Name;
    }
    row.append(name,el("span",dates.format(f.Modified)),el("span",f.Dir?"—":bytes(f.Size)),action);
    frag.append(row);
  }
  if (!rows.length) frag.append(el("p",query?"No matching files or folders":"This folder is empty","empty"));
  $("rows").replaceChildren(frag);
}
async function navigate(dir,push) {
  const request = ++sequence;
  try {
    const res = await fetch("/list?"+new URLSearchParams({dir}));
    if (request!==sequence) return;
    if (res.status===401) return expired();
    if (!res.ok) {
      if (dir!==".") return navigate(".",false);
      return fail("Cannot load the shared folder. Refresh to try again.");
    }
    const data = await res.json();
    if (request!==sequence) return;
    files = data;
    folder = dir;
    if (push) history.pushState({dir},"","/");
    else history.replaceState({dir},"","/");
    $("filter").value = "";
    $("title").textContent = dir==="."?"Shared files":dir.split("/").pop();
    const parts = dir==="." ? [] : dir.split("/");
    $("crumbs").replaceChildren();
    ["Home",...parts].forEach((part,i)=>{
      if (i) $("crumbs").append(icon("arrow"));
      const button = el("button",part);
      button.onclick = () => navigate(i?parts.slice(0,i).join("/") : ".",true);
      $("crumbs").append(button);
    });
    render();
    $("library").hidden = false;
    $("message").hidden = true;
    active = true;
    status(true);
    heartbeat();
    window.scrollTo(0,0);
  } catch {if(request===sequence) fail("Host unavailable. Refresh to reconnect.")}
}
document.querySelectorAll("[data-sort]").forEach(button => button.onclick = () => {
  const key = button.dataset.sort;
  direction = key===sortKey ? -direction : 1;
  sortKey = key;
  document.querySelectorAll("[data-sort]").forEach(b => b.textContent=b.dataset.sort);
  button.textContent += direction===1?" ↑":" ↓";
  render();
});
$("filter").oninput=render;
$("reload").onclick=()=>navigate(folder,false);
window.onpopstate=e=>{if (!location.hash) navigate(e.state?.dir || ".",false)};
window.onhashchange=()=>{if (location.hash) start()};
document.addEventListener("visibilitychange",heartbeat);
setInterval(heartbeat,12000);
async function start(){
  const token=location.hash.slice(1);
  if (token) {
    active=false;
    const request=++sequence;
    history.replaceState(null,"","/");
    try{
      const res=await fetch("/session",{method:"POST",body:token});
      if(request!==sequence) return;
      if (!res.ok) return expired();
    }catch{return fail("Cannot connect. Reopen your private link to retry.")}
  }
  navigate(history.state?.dir||".",false);
}
start();
