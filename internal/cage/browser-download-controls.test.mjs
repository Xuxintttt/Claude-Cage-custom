import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtempSync, rmSync, writeFileSync, readFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import vm from "node:vm";
import { DownloadManager } from "./browser-downloads.mjs";

const id = "11111111-1111-4111-8111-111111111111";
function fixture(t, control) {
  const directory = mkdtempSync(join(tmpdir(), "cage-controls-"));
  t.after(() => rmSync(directory, { recursive: true, force: true }));
  const manager = new DownloadManager({ directory, control, save: async () => ({ok:true, path:"/shared/file.zip"}) });
  manager.begin(id, "file.zip");
  return {manager, directory};
}
test("pause and resume use confirmed browser state and retain byte progress", async t => {
  const calls = [];
  const {manager} = fixture(t, async (action, guid) => {
    calls.push([action, guid]);
    return {id:guid,state:"in_progress",paused:action==="pause",canResume:true,receivedBytes:40,totalBytes:100};
  });
  await manager.transfer("pause", id);
  assert.equal(manager.snapshot()[0].state, "paused");
  manager.progress({guid:id,state:"inProgress",receivedBytes:42,totalBytes:100});
  assert.equal(manager.snapshot()[0].receivedBytes, 42);
  await manager.transfer("resume", id);
  assert.equal(manager.snapshot()[0].state, "downloading");
  assert.deepEqual(calls, [["pause",id],["resume",id]]);
});
test("a rejected pause never fabricates paused state; arbitrary records are rejected", async t => {
  let calls = 0;
  const {manager} = fixture(t, async () => { calls++; throw new Error("download disappeared"); });
  await assert.rejects(manager.transfer("pause", id), /disappeared/);
  assert.equal(manager.snapshot()[0].state, "downloading");
  await assert.rejects(manager.transfer("pause", "../../other"));
  assert.equal(calls, 1);
});
test("completed transfer wins a race against a late pause response", async t => {
  let resolve;
  const {manager,directory} = fixture(t, () => new Promise(r => {resolve=r;}));
  const pending = manager.transfer("pause", id);
  writeFileSync(join(directory,"Downloads",id), "done");
  manager.progress({guid:id,state:"completed",receivedBytes:4,totalBytes:4});
  await manager.queue;
  resolve({id,state:"in_progress",paused:true,canResume:true});
  await pending;
  assert.equal(manager.snapshot()[0].state, "saved");
});
test("interrupted transfers retain reasons and resume only when Chrome permits", async t => {
  const {manager} = fixture(t, async () => ({id,state:"in_progress",canResume:true}));
  manager.syncBrowser([{id,state:"interrupted",error:"NETWORK_FAILED",canResume:true}]);
  assert.equal(manager.snapshot()[0].state,"failed");
  assert.match(manager.snapshot()[0].error,/NETWORK_FAILED/);
  assert.equal(manager.snapshot()[0].canResume,true);
  await manager.transfer("resume",id);
  assert.equal(manager.snapshot()[0].state,"downloading");
  manager.syncBrowser([{id,state:"interrupted",error:"SERVER_BAD_CONTENT",canResume:false}]);
  await assert.rejects(manager.transfer("resume",id),/原网页/);
});
test("extension controls only exact Cage GUID filenames and exposes no URLs", async () => {
  const items = [
    {id:7,filename:`/home/cage-browser/Downloads/${id}`,state:"in_progress",paused:false,canResume:true,bytesReceived:12,totalBytes:30,url:"https://private/token"},
    {id:8,filename:`/tmp/${id}`,state:"in_progress"},
  ];
  const calls=[];
  const context = vm.createContext({chrome:{downloads:{
    search:async query => query.id ? items.filter(x=>x.id===query.id) : items,
    pause:async id => {calls.push(id);items[0].paused=true;},
  }}});
  vm.runInContext(readFileSync(new URL("./split-extension/downloads.js",import.meta.url),"utf8"),context);
  const result=await context.manageCageDownloads({action:"pause",ids:[id]});
  assert.deepEqual(calls,[7]);
  assert.equal(result[0].paused,true);
  assert.equal(result[0].receivedBytes,12);
  assert.equal("url" in result[0],false);
  await assert.rejects(context.manageCageDownloads({action:"pause",ids:["../../other"]}));
  items[0].filename=`/home/cage-browser/Downloads/${id}.crdownload`;
  await assert.rejects(context.manageCageDownloads({action:"pause",ids:[id]}));
});
test("discarded staged downloads are not resurrected by Chrome history", async t => {
  const {manager,directory}=fixture(t,async()=>{});
  manager.save=async()=>{throw new Error("disk unavailable");};
  writeFileSync(join(directory,"Downloads",id),"done");
  manager.progress({guid:id,state:"completed",receivedBytes:4,totalBytes:4});
  await manager.queue;
  manager.discard(id);
  manager.syncBrowser([{id,state:"complete",receivedBytes:4,totalBytes:4}]);
  assert.equal(manager.snapshot()[0].state,"canceled");
});
test("an active download remains controllable after more than 1000 historical downloads", async()=>{
  const items=Array.from({length:1001},(_,i)=>({id:i,filename:`/home/cage-browser/Downloads/00000000-0000-4000-8000-${String(i).padStart(12,"0")}`,state:"complete"}));
  items.push({id:2000,filename:`/home/cage-browser/Downloads/${id}`,state:"in_progress",paused:false,canResume:true});
  const paused=[];
  const context=vm.createContext({chrome:{downloads:{
    search:async query=>query.id!==undefined ? items.filter(x=>x.id===query.id) : items.filter(x=>new RegExp(query.filenameRegex).test(x.filename)).slice(0,query.limit),
    pause:async value=>{paused.push(value);items.at(-1).paused=true;},
  }}});
  vm.runInContext(readFileSync(new URL("./split-extension/downloads.js",import.meta.url),"utf8"),context);
  const result=await context.manageCageDownloads({action:"pause",ids:[id]});
  assert.deepEqual(paused,[2000]);
  assert.equal(result[0].paused,true);
});
