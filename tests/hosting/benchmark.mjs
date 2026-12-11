import { chromium } from "playwright";
import { createServer } from "node:http";
import { readFileSync, mkdtempSync, writeFileSync, rmSync } from "node:fs";
import { spawn, execFileSync } from "node:child_process";
import { createHash } from "node:crypto";
import { tmpdir } from "node:os";
import { gzipSync } from "node:zlib";
import { once } from "node:events";
import readline from "node:readline";
import { pilot } from "./pilot.mjs";
const tests = (process.argv[2] ?? "direct").split(",");
const { RELAY_TUNNEL_BINARY, RELAY_CLOUDFLARED, RELAY_FONT, RELAY_CHROMIUM } = process.env;
if (!RELAY_FONT) throw new Error("Set RELAY_FONT to a local test fixture .woff2 file");
if (tests.some(mode => mode !== "direct") && !RELAY_TUNNEL_BINARY) {
 throw new Error("Set RELAY_TUNNEL_BINARY to the absolute path of relay");
}
if (tests.some(mode => mode.includes("cf-")) && !RELAY_CLOUDFLARED) {
 throw new Error("Set RELAY_CLOUDFLARED to the absolute path of the pinned cloudflared");
}
const root = RELAY_FONT;
const assets = new Map([
  ["/site.css", ["text/css", "@font-face{font-family:Fixture;src:url('/font.woff2')} body{font-family:Fixture;color:rgb(24,70,120)}"]],
  ["/font.woff2", ["font/woff2", readFileSync(root)]],
  ["/site.js", ["text/javascript", "fetch('/api/ready.json').then(r=>r.json()).then(x=>document.body.dataset.ready=x.status);"]],
  ["/api/ready.json",["application/json",'{"status":"ready"}']],
]);
const groups = Number(process.env.RELAY_RESOURCE_GROUPS ?? 40);
if (!Number.isInteger(groups) || groups < 1 || groups > 80) throw new Error("Invalid resource count");
for (let i=0;i<groups;i++){
  assets.set(`/r${i}.css`,["text/css",`.r${i}{padding:${i}px}`]);
  assets.set(`/r${i}.js`,["text/javascript",`window.fixture = (window.fixture ?? 0) + 1;`]);
  assets.set(`/r${i}.svg`,["image/svg+xml",`<svg xmlns="http://www.w3.org/2000/svg" width="70" height="18"><rect width="70" height="18" fill="#364f79"/></svg>`]);
}
const head=Array.from(assets).filter(([, [type]])=>type==="text/css" || type==="text/javascript").map(([path,[type]])=>type==="text/css"?`<link rel="stylesheet" href="${path}">`:`<script defer src="${path}"></script>`).join("");
const images=Array.from(assets).filter(([, [type]])=>type==="image/svg+xml").map(([path])=>`<img alt="Fixture image" src="${path}">`).join("");
const html=`<!doctype html><meta charset="utf-8"><title>Relay 0.4 multi-asset test</title><link rel="icon" href="data:,"><link rel="preload" href="/font.woff2" as="font" type="font/woff2" crossorigin>${head}<h1>Relay 0.4 multi-asset test</h1><p>HTML, CSS, JS, fonts, images and API</p><div>${images}</div>`;
const server=createServer((req,res)=>{
 const [type,data]=req.url==="/"?["text/html",html]:assets.get(req.url)??["text/plain","missing"];
 const compressed=type==="text/css" && req.headers["accept-encoding"]?.includes("gzip");
 const body=compressed?gzipSync(data):Buffer.from(data);
 res.writeHead(req.url==="/"||assets.has(req.url)?200:404,{"Content-Type":type,"Content-Length":body.length,
  "Cache-Control":"no-cache",...(compressed?{"Content-Encoding":"gzip"}:{})});
 res.end(req.method==="HEAD"?undefined:body);
});
server.listen(0,"127.0.0.1");
await once(server,"listening");
const port=server.address().port;
assets.set("/sample.mp4", ["video/mp4", Buffer.alloc(4 << 20, 42)]);
let localPilot;
let browser;
const scratch=mkdtempSync(tmpdir()+"/relay04-");
let live;
async function stop() {
 if (!live) return;
 const proc=live;live=null;
 if(proc.exitCode!==null || proc.signalCode!==null) return;
 if(proc.relay) proc.stdin.end(); else proc.kill("SIGTERM");
 const timer=setTimeout(()=>proc.kill("SIGKILL"),3500);
 try{await once(proc,"exit");}finally{clearTimeout(timer);}
}
function start(mode) {
 return new Promise((resolve,reject)=>{
  const timer=setTimeout(()=>reject(new Error("provider startup timed out: "+[...signals].slice(0,3).join(", "))),70000);
  const started=performance.now();
  const signals=new Set();
  let announced;
  function finish(value){clearTimeout(timer);resolve(value);}
  function fail(error){clearTimeout(timer);reject(error);}
  const official=mode.startsWith("official");
  if(mode.startsWith("official-cf-")) {
   live=spawn(RELAY_CLOUDFLARED,["tunnel","--url","http://127.0.0.1:"+port,"--protocol",mode.split("-").at(-1),"--retries","2","--no-autoupdate"]);
  }else if(official) {
   const pinggy=mode==="official-pinggy";
   const host=pinggy?"free.pinggy.io":"localhost.run";
   const portSSH=pinggy?"443":"22";
   const scan=execFileSync("/usr/bin/ssh-keyscan",["-T","6","-t",pinggy?"rsa":"ed25519","-p",portSSH,host],{stdio:["ignore","pipe","ignore"],encoding:"utf8"});
   const expected=pinggy?"nFd5rfJMGuZXvfeRzJ/BtT3TfksAxTWMajcrHRcI7AM":"pG6qrBxubYfWa1Zadu/V0NUgjEDiBds/7e2xzte/QNM";
   const key=scan.split("\n").find(line=>{
    const row=line.trim().split(/\s+/);
    return row.length===3 && !line.startsWith("#") &&
     createHash("sha256").update(Buffer.from(row[2],"base64")).digest("base64").replace(/=+$/,"")===expected;
   });
   if(!key){fail(new Error("SSH key mismatch"));return;}
   const filename=scratch+"/known_hosts";writeFileSync(filename,key+"\n",{mode:0o600});
   live=spawn("/usr/bin/ssh",["-F","/dev/null","-T","-p",portSSH,"-o","ConnectTimeout=8","-o","ForwardAgent=no","-o","StrictHostKeyChecking=yes","-o","UserKnownHostsFile="+filename,
    "-o","GlobalKnownHostsFile=/dev/null",...(pinggy?["-o","PreferredAuthentications=password","-o","NumberOfPasswordPrompts=1"]:["-o","BatchMode=yes"]),"-o","IdentityFile=none","-o","IdentityAgent=none",
    "-o","ExitOnForwardFailure=yes","-R",(pinggy?"0":"80")+":127.0.0.1:"+port,(pinggy?"http":"nokey")+"@"+host],{env:{PATH:"/usr/bin:/bin",SSH_ASKPASS:"/usr/bin/true",SSH_ASKPASS_REQUIRE:"force"}});
  }else{
   live=spawn(RELAY_TUNNEL_BINARY,["__desktop"]);
   live.relay=true;
   live.stdin.write(JSON.stringify({version:1,action:mode.startsWith("cf-")?"quick":mode.startsWith("pinggy-")?"pinggy":"localhost-run",port,cloudflared:RELAY_CLOUDFLARED,noInspector:mode.endsWith("minimal")})+"\n");
  }
  for(const stream of [live.stdout, live.stderr]) {
   readline.createInterface({input:stream}).on("line",line=>{
    if(official){
     const url=/https:\/\/(?:[a-z0-9]+\.app\.lhr\.life|[a-z0-9-]+\.(?:trycloudflare\.com|run\.pinggy-free\.link|free\.pinggy\.online|a\.pinggy\.io))\b/.exec(line)?.[0];
     if(url) { announced=url; if(!mode.startsWith("official-cf-")) finish({url,connectMs:Math.round(performance.now()-started)}); }
     if(mode.startsWith("official-cf-") && announced && /Registered tunnel connection/i.test(line)) finish({url:announced,connectMs:Math.round(performance.now()-started)});
     if(/timeout: no recent network activity|TLS handshake|failed to dial|failed to serve/i.test(line)) signals.add(line.replace(/^[^ ]+ (?:ERR|WRN) /,"").split(" connIndex=")[0].slice(0,150));
    }else if(line.startsWith("{")){
     const value=JSON.parse(line);
     if(value.publicUrl) finish({url:value.publicUrl,connectMs:Math.round(performance.now()-started),health:value.health});
     if(value.status==="error")fail(new Error(value.code));
     if(value.status && value.code) signals.add(value.code);
    }
   });
  }
  live.once("exit",()=>fail(new Error("provider exited")));
  live.once("error",fail);
 });
}
async function runBrowser(url) {
 const context=await browser.newContext({viewport:{width:1200,height:800}});
 const page=await context.newPage();
 const runs=[];
 try {
  for(const sample of ["cold","repeat"]){
   const failures=[], errors=[], responses=new Set();
   const onResponse=r=>{if(r.status()>=400) failures.push(new URL(r.url()).pathname+":"+r.status()); else responses.add(new URL(r.url()).pathname);};
   const onFailed=r=>failures.push(new URL(r.url()).pathname+":"+r.failure()?.errorText);
   const onError=e=>errors.push(e.message);
   page.on("response",onResponse);page.on("requestfailed",onFailed);page.on("pageerror",onError);
   await page.addInitScript(()=>new PerformanceObserver(x=>{window.relayLCP=x.getEntries().at(-1).startTime;}).observe({type:"largest-contentful-paint",buffered:true}));
   for(let retry=0;;retry++){
    try { await page.goto(url,{waitUntil:"load",timeout:33000}); break; }
    catch (error) {
     if(retry===4 || !/ERR_NAME_NOT_RESOLVED/.test(error.message)) throw error;
     await page.waitForTimeout(1400);
    }
   }
   await page.waitForFunction(()=>document.body.dataset.ready==="ready", undefined, {timeout:3500}).catch(()=>undefined);
   await page.evaluate(()=>document.fonts.ready);
   await page.waitForTimeout(400);
   const result=await page.evaluate(()=>{
    const nav=performance.getEntriesByType("navigation")[0];
    const paints=performance.getEntriesByType("paint");
    const entries=performance.getEntriesByType("resource");
    return {protocol:nav.nextHopProtocol, transferBytes:nav.transferSize+entries.reduce((sum,e)=>sum+e.transferSize,0),
     ttfbMs:Math.round(nav.responseStart),loadMs:Math.round(nav.loadEventEnd),
     fcpMs:Math.round(paints.find(p=>p.name==="first-contentful-paint")?.startTime??0)||null,lcpMs:Math.round(window.relayLCP??0)||null,
     style:getComputedStyle(document.body).color, font:document.fonts.check("16px Fixture"),
     scripts:window.fixture, loadedImages:[...document.images].filter(i=>i.complete&&i.naturalWidth>0).length};
   });
   const expected=groups*3+5;
   runs.push({sample, ...result, requests:responses.size, expected, failures, errors});
   page.off("response",onResponse);page.off("requestfailed",onFailed);page.off("pageerror",onError);
  }
  const throughput = await page.evaluate(async () => {
    const start=performance.now();
    const response=await fetch("/sample.mp4",{cache:"no-store"});
    const bytes=(await response.arrayBuffer()).byteLength;
    return {status:response.status,bytes,ms:Math.round(performance.now()-start)};
  }).catch(()=>null);
  return {runs,throughput};
 }finally{await context.close();}
}
try {
 localPilot=tests.some(mode => mode === "gateway" || mode === "permanent") ? await pilot(port, html, assets) : null;
 const args=localPilot?.fingerprints.length ? ["--host-resolver-rules=MAP *.test 127.0.0.1",
   "--ignore-certificate-errors-spki-list="+localPilot.fingerprints.join(",")] : [];
 browser=await chromium.launch({executablePath:RELAY_CHROMIUM,args});
 for(const mode of tests){
  try{
   const {url,...details}=mode==="direct"?{url:"http://127.0.0.1:"+port}:mode==="gateway"||mode==="permanent"?await localPilot.start(mode):await start(mode);
   if(mode.startsWith("official")) await new Promise(r=>setTimeout(r,2000));
   try { console.log(JSON.stringify({mode,...details,...await runBrowser(url)})); } catch(error) { console.log(JSON.stringify({mode,...details,error:error.message?.split("\n")[0]?.replace(/https:\/\/[^/\s]+/g,"[public address]")})); }
  }catch(e){console.log(JSON.stringify({mode,error:e.message?.split("\n")[0]?.replace(/https?:\/\/[^/\s]+/g,"[provider]")}));}
  finally{await stop();}
 }
}finally{
 try { await browser?.close(); }
 finally {
  try { await localPilot?.stop(); }
  finally { server.close(); rmSync(scratch,{recursive:true,force:true}); }
 }
}
