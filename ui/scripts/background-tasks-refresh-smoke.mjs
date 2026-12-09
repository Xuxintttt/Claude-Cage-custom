import assert from "node:assert/strict";
import {mkdir} from "node:fs/promises";
import {createWorkbench} from "./workbench-fixture.mjs";
const out=process.env.CAGE_TASK_SCREENSHOTS;
const desktop="fixture-only";
let mode="ok", delay=0, statusFailure=false;
let downloads=[
 {id:"writing",desktop,target:"desktop",name:"应用导出示例.pdf",state:"downloading",receivedBytes:700,totalBytes:1000,canStopWaiting:true},
 {id:"ended",desktop,target:"desktop",name:"已保存示例.txt",state:"saved",canDismiss:true,autoPrompt:false},
 {id:"unknown",desktop,target:"desktop",name:"待确认示例.zip",state:"future-state",canDismiss:true},
];
const requests={desktop:0,browser:0,status:0}, native=[];
const fixture=await createWorkbench({nativeRequest:async body=>{native.push(body);return {canceled:true};},beforeNavigate:async(page,state)=>{
 state.status.ready=true;state.status.vm_running=true;
 await page.route("**/api/input/files/desktop/requests",async route=>{
   requests.desktop++;
   const captured=structuredClone(downloads);
   if(delay) await new Promise(resolve=>setTimeout(resolve,delay));
   if(mode==="fail") return route.fulfill({status:503,contentType:"text/plain",body:"fixture desktop unavailable"});
   await route.fulfill({json:{uploads:[],downloads:captured}});
 });
 await page.route("**/api/browser/tabs",async route=>{requests.browser++;await route.fulfill({json:{tabs:[],active:"",downloads:[]}});});
 await page.route("**/api/status",async route=>{requests.status++;await route.fulfill(statusFailure?{status:503,contentType:"text/plain",body:"fixture controller unavailable"}:{json:state.status});});
 await page.route("**/api/input/files/download-dismiss",async route=>{
   const body=route.request().postDataJSON();assert.equal(body.target,"desktop");assert.equal(body.desktop,desktop);
   downloads=downloads.filter(item=>item.id!==body.id);mode="fail";
   await route.fulfill({json:{ok:true}});
 });
 await page.route(url=>!['127.0.0.1','localhost'].includes(url.hostname),route=>route.abort());
}});
const {browser,page,errors}=fixture;
try {
 await page.getByRole("button",{name:/^后台任务/}).click();
 const dialog=page.getByRole("dialog",{name:"后台任务",exact:true});
 const row=id=>dialog.locator(`[data-task-id="${id}"]`);
 await row("writing").getByText("应用正在写入文件",{exact:true}).waitFor();
 assert.equal(await row("writing").locator("progress").count(),0);
 assert.doesNotMatch(await row("writing").innerText(),/\/s/);
 await row("unknown").getByText("状态待确认",{exact:true}).waitFor();
 assert.equal(await row("unknown").getByRole("button").count(),0);
 await row("ended").getByRole("button",{name:"清除记录",exact:true}).waitFor();
 await page.waitForTimeout(6500);
 assert.equal(await row("ended").count(),1,"completed history vanished after sidebar timeout");
 const before={...requests};delay=450;
 await dialog.getByRole("button",{name:"刷新任务",exact:true}).click();
 await dialog.getByRole("button",{name:"正在刷新…",exact:true}).waitFor();
 assert.equal(await dialog.getByRole("button",{name:"正在刷新…",exact:true}).isDisabled(),true);
 await dialog.getByText(/^最近完整刷新/).waitFor();
 for(const source of Object.keys(requests)) assert.ok(requests[source]>before[source],`${source} not refreshed`);
 delay=0;
 if(out) {await mkdir(out,{recursive:true});await page.screenshot({path:`${out}/后台任务-宽屏测试.png`});}
 const lastSuccess=await dialog.locator(".background-tasks-refresh-status").innerText();
 mode="fail";
 await dialog.getByRole("button",{name:"刷新任务",exact:true}).click();
 await dialog.getByRole("alert").filter({hasText:"刷新未完成"}).waitFor();
 assert.equal(await dialog.locator(".background-tasks-refresh-status").innerText(),lastSuccess,"failure faked refresh timestamp");
 assert.equal(await row("ended").count(),1,"failure discarded history");
 assert.equal(await row("writing").getByRole("button").count(),0,"stale task still actionable");
 mode="ok";
 await dialog.getByRole("button",{name:"刷新任务",exact:true}).click();
 await row("writing").getByRole("button",{name:"结束等待",exact:true}).waitFor();
 await row("ended").getByRole("button",{name:"清除记录",exact:true}).click();
 await dialog.getByRole("alert").filter({hasText:"操作已返回，但状态刷新失败"}).waitFor();
 assert.equal(await row("ended").count(),1,"successful action optimistically removed unconfirmed snapshot");
 mode="ok";
 await dialog.getByRole("button",{name:"刷新任务",exact:true}).click();
 await row("ended").waitFor({state:"hidden"});
 statusFailure=true;
 await dialog.getByRole("button",{name:"刷新任务",exact:true}).click();
 await dialog.getByText(/后台连接中断，已暂停任务操作/).waitFor();
 assert.equal(await row("writing").getByRole("button").count(),0);
 statusFailure=false;
 await dialog.getByRole("button",{name:"刷新任务",exact:true}).click();
 await row("writing").getByRole("button",{name:"结束等待",exact:true}).waitFor();
 await page.setViewportSize({width:480,height:600});
 await page.waitForTimeout(100);
 const geometry=await dialog.evaluate(el=>({width:el.getBoundingClientRect().width,right:el.getBoundingClientRect().right,viewport:innerWidth,overflow:el.scrollWidth>el.clientWidth}));
 assert.ok(geometry.width<=geometry.viewport && geometry.right<=geometry.viewport && !geometry.overflow,JSON.stringify(geometry));
 await dialog.locator(".background-tasks-detail").evaluate(el=>el.scrollTop=el.scrollHeight);
 const refreshBox=await dialog.getByRole("button",{name:"刷新任务",exact:true}).boundingBox();
 assert.ok(refreshBox.y>=0 && refreshBox.y+refreshBox.height<600,"toolbar scrolled out of view");
 if(out) await page.screenshot({path:`${out}/后台任务-窄屏测试.png`});
 assert.equal(native.filter(item=>item.action==="saveBrowserDownload").length,0);
 assert.deepEqual(errors,[]);
 console.log("PASS: three-source awaited refresh, delayed loading, failed refresh retains records/time, post-action refresh failure, authoritative removal, unknown state, history retention, disconnect controls, local-write semantics and responsive sticky toolbar");
} finally {await browser.close();}
