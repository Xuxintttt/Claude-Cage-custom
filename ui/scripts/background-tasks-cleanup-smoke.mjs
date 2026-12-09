import assert from "node:assert/strict";
import {createWorkbench} from "./workbench-fixture.mjs";

const waitingID="355f466a-15a8-44fb-a858-029f5ff866ac";
const failedID="5efc2178-2844-45de-bbf8-35ed52150e12";
const desktop="session-test";
let downloads=[
  {id:waitingID,desktop,target:"desktop",name:"等待文件.png",state:"awaiting_file",canStopWaiting:true},
  {id:failedID,desktop,target:"desktop",name:"失败文件.png",state:"failed",error:"测试保存失败",canDismiss:true},
];
const calls=[],nativeCalls=[];
let rejectDismiss=true;
const fixture=await createWorkbench({
  nativeRequest:async(body)=>{nativeCalls.push(body);return {canceled:true};},
  beforeNavigate:async(page,state)=>{
    state.status.ready=true;state.status.vm_running=true;
    await page.route("**/api/input/files/desktop/requests",route=>route.fulfill({json:{uploads:[],downloads}}));
    await page.route("**/api/input/files/download-*",async(route)=>{
      const action=new URL(route.request().url()).pathname.split("/").at(-1);
      const body=route.request().postDataJSON();calls.push({action,body});
      assert.equal(body.target,"desktop");assert.equal(body.desktop,desktop);
      if(action==="download-stop-waiting") {
        assert.equal(body.id,waitingID);
        downloads=downloads.map(item=>item.id===waitingID ? {...item,state:"canceled",canStopWaiting:false,canDismiss:true}:item);
      } else if(action==="download-dismiss") {
        if(rejectDismiss) return route.fulfill({status:409,contentType:"text/plain; charset=utf-8",body:"文件仍在写入，请刷新"});
        downloads=downloads.filter(item=>item.id!==body.id);
      } else throw new Error(`Unexpected action ${action}`);
      await route.fulfill({json:{ok:true}});
    });
    // This isolated fixture must never send a request to any external host.
    await page.route(url=>!['127.0.0.1','localhost'].includes(url.hostname),route=>route.abort());
  },
});
const {browser,page,errors}=fixture;
try {
  await page.getByRole("button",{name:/^后台任务/}).click();
  const dialog=page.getByRole("dialog",{name:"后台任务",exact:true});
  await dialog.getByText("等待应用写入文件",{exact:true}).waitFor();
  assert.equal(nativeCalls.filter(call=>call.action==="saveBrowserDownload").length,0);
  await dialog.getByRole("button",{name:"清除记录",exact:true}).click();
  await dialog.getByRole("alert").filter({hasText:"文件仍在写入"}).waitFor();
  assert.equal(await dialog.getByText("失败文件.png",{exact:true}).count(),1,"rejected removal hid task");
  await dialog.getByRole("button",{name:"结束等待",exact:true}).click();
  await dialog.getByText("已结束等待",{exact:true}).waitFor();
  rejectDismiss=false;
  await dialog.getByRole("button",{name:/^清除已结束记录/}).click();
  await dialog.getByText(/当前没有待处理任务/).waitFor();
  assert.deepEqual(downloads,[]);
  assert.equal(calls.filter(call=>call.action==="download-stop-waiting").length,1);
  assert.equal(calls.filter(call=>call.action==="download-dismiss").length,3);
  await dialog.getByRole("button",{name:"刷新任务",exact:true}).click();
  await dialog.getByText(/^最近完整刷新/).waitFor();
  assert.deepEqual(errors,[]);
  console.log("PASS: awaiting-file, no premature Save As, authoritative removal, failed removal retained, stop tracking, bulk terminal cleanup, owning-desktop routing and refresh");
} finally {await browser.close();}
