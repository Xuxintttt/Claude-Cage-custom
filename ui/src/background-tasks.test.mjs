import {test} from "node:test";
import assert from "node:assert/strict";
import {TaskTracker, taskProgress, taskActions, taskActionRequest, hasTaskTelemetry, taskGroup, taskStateLabel, showsTaskTransfer} from "./background-tasks.mjs";
const file=(state,receivedBytes=0,extra={})=>({id:"one",name:"file.zip",state,receivedBytes,totalBytes:1000,...extra});
test("details retain authoritative history after sidebar collapse, including initial history",()=>{
 const t=new TaskTracker(), options={includeHistory:true};
 const saved=file("saved",1000,{target:"desktop",canDismiss:true});
 const [initial]=t.update([saved],null,1000,true,options);
 assert.equal(initial.sidebarVisible,false);
 assert.deepEqual(taskActions(initial),["dismiss"]);
 t.update([file("downloading",0,{target:"desktop"})],null,2000,true,options);
 assert.equal(t.update([saved],null,3000,true,options)[0].sidebarVisible,true);
 const [late]=t.update([saved],null,100000,true,options);
 assert.equal(late.sidebarVisible,false);
 assert.equal(taskGroup(late),"finished");
 assert.equal(t.update([],null,100001,true,options).length,0);
});
test("unknown backend states remain visible without guessed controls",()=>{
 const [unknown]=new TaskTracker().update([file("future-state",100,{canPause:true,canDismiss:true})],null,1000);
 assert.equal(unknown.state,"unknown");assert.equal(unknown.originalState,"future-state");
 assert.equal(taskGroup(unknown),"unconfirmed");assert.deepEqual(taskActions(unknown),[]);
});
test("controller loss suspends maintenance while VM readiness alone does not",()=>{
 const job={id:"boot",running:true,message:"正在准备环境"};
 const t=new TaskTracker();
 assert.equal(t.update([],job,1000,false,{controllerAvailable:true})[0].state,"running");
 const [stale]=t.update([],job,2000,false,{controllerAvailable:false});
 assert.equal(stale.state,"waiting");assert.equal(stale.available,false);
 assert.equal(taskGroup(stale),"unconfirmed");assert.equal(stale.speed,null);
});
test("application writing never presents file growth as network speed",()=>{
 const t=new TaskTracker();
 t.update([file("downloading",0,{target:"desktop"})],null,1000);
 const [writing]=t.update([file("downloading",500,{target:"desktop"})],null,2000);
 assert.equal(writing.speed,null);assert.equal(showsTaskTransfer(writing),false);
 assert.equal(taskStateLabel(writing),"应用正在写入文件");
 assert.equal(showsTaskTransfer(file("downloading",500)),true);
});
test("speed is measured from file bytes and goes idle without fresh progress",()=>{
 const t=new TaskTracker();
 assert.equal(t.update([file("downloading",0)],null,1000)[0].speed,0);
 assert.equal(t.update([file("downloading",500)],null,2000)[0].speed,500);
 assert.equal(t.update([file("downloading",500)],null,6000)[0].speed,0);
 assert.equal(t.update([file("paused",500)],null,7000)[0].speed,0);
 assert.equal(t.update([file("downloading",100)],null,8000)[0].speed,0);
});
test("only newly completed tasks linger; failed tasks retain their reason",()=>{
 const t=new TaskTracker();
 assert.equal(t.update([file("saved")],null,1000).length,0);
 t.update([file("downloading")],null,2000);
 assert.equal(t.update([file("saved",1000)],null,3000).length,1);
 assert.equal(t.update([file("saved",1000)],null,10000).length,0);
 assert.equal(t.update([file("failed",400,{error:"network lost"})],null,20000)[0].error,"network lost");
 assert.equal(t.update([file("failed",400,{error:"network lost"})],null,90000).length,1);
});
test("unknown size stays indeterminate and transfer controls require real capabilities",()=>{
 assert.equal(taskProgress(file("downloading",100,{totalBytes:0})),null);
 assert.equal(taskProgress(file("downloading",2000)),100);
 assert.deepEqual(taskActions(file("downloading")),[]);
 assert.deepEqual(taskActions(file("downloading",0,{canPause:true})),["pause","cancel"]);
 assert.deepEqual(taskActions(file("failed",400,{canResume:true})),["resume"]);
 assert.deepEqual(taskActions(file("failed",400,{retryable:true})),["retry"]);
 assert.deepEqual(taskActions(file("downloading",0,{target:"desktop",canPause:true})),[]);
});
test("maintenance progress uses actual received bytes and completion auto collapses",()=>{
 const t=new TaskTracker();
 const job={id:"install",running:true,message:"安装组件",setup_progress:{received:200,total:800,bytes_per_second:50,label:"下载组件"}};
 const [task]=t.update([],job,1000);
 assert.equal(taskProgress(task),25);
 assert.equal(task.speed,50);
 assert.equal(t.update([],{...job,running:false},2000).length,1);
 assert.equal(t.update([],{...job,running:false},9000).length,0);
});
test("ordinary maintenance jobs preserve unknown byte counts instead of inventing zero traffic",()=>{
 const t=new TaskTracker();
 const job={id:"proxy",running:true,message:"正在应用代理"};
 const [task]=t.update([],job,1000);
 assert.equal(task.receivedBytes,null);
 assert.equal(task.speed,null);
 assert.equal(hasTaskTelemetry(task),false);
 assert.equal(taskProgress(task),null);
 const [download]=t.update([],{...job,setup_progress:{received:0,total:900}},2000);
 assert.equal(hasTaskTelemetry(download),true);
 assert.equal(taskProgress(download),0);
 assert.equal(download.speed,null);
});
test("lost guest connection suspends cached downloads and controls until a fresh snapshot",()=>{
 const t=new TaskTracker();
 const pending=file("downloading",200,{canPause:true});
 t.update([pending],null,1000,true);
 assert.equal(t.update([{...pending,receivedBytes:400}],null,2000,true)[0].speed,200);
 const [waiting]=t.update([{...pending,receivedBytes:400}],null,3000,false);
 assert.equal(waiting.state,"waiting");
 assert.equal(waiting.speed,null);
 assert.deepEqual(taskActions(waiting),[]);
 assert.equal(waiting.receivedBytes,400);
 assert.equal(t.update([pending],null,20000,false)[0].state,"waiting");
 const [resumed]=t.update([{...pending,receivedBytes:700}],null,21000,true);
 assert.equal(resumed.state,"downloading");
 assert.equal(resumed.speed,0);
 assert.deepEqual(taskActions(resumed),["pause","cancel"]);
 const failed=file("failed",400,{error:"original failure",canResume:true,retryable:true});
 const [offlineFailure]=t.update([failed],null,22000,false);
 assert.equal(offlineFailure.error,"original failure");
 assert.equal(offlineFailure.state,"failed");
 assert.deepEqual(taskActions(offlineFailure),[]);
 const [job]=t.update([],{id:"install",running:true,message:"安装组件"},23000,false);
 assert.equal(job.state,"running");
});
test("a stale download source suspends only its own transfers",()=>{
 const t=new TaskTracker();
 const results=t.update([
   file("downloading",300,{available:false,canPause:true}),
   file("saving",500,{target:"desktop",available:true}),
 ],null,1000,true);
 assert.equal(results.find(item=>item.target!=="desktop").state,"waiting");
 assert.equal(results.find(item=>item.target==="desktop").state,"saving");
 assert.equal(results.find(item=>item.target!=="desktop").speed,null);
});

test("awaiting an application file remains visible without inventing transfer progress",()=>{
 const t=new TaskTracker();
 const pending=file("awaiting_file",null,{target:"desktop",totalBytes:null,canStopWaiting:true});
 for (const now of [1000,120000]) {
   const [task]=t.update([pending],null,now);
   assert.equal(task.state,"awaiting_file");
   assert.equal(hasTaskTelemetry(task),false);
   assert.equal(taskProgress(task),null);
   assert.deepEqual(taskActions(task),["stop-waiting"]);
 }
 const [offline]=t.update([pending],null,121000,false);
 assert.equal(offline.state,"waiting");
 assert.equal(offline.speed,null);
 assert.throws(()=>taskActionRequest(offline,"stop-waiting"),/任务状态已变化/);
 const [reconnected]=t.update([pending],null,122000,true);
 assert.equal(reconnected.state,"awaiting_file");
 assert.deepEqual(taskActions(reconnected),["stop-waiting"]);
});

test("desktop cleanup requires both the current state and a service capability",()=>{
 const capabilities={target:"desktop",canStopWaiting:true,canDismiss:true,canPause:true,canResume:true};
 for (const state of ["awaiting_file","downloading"]) {
   assert.deepEqual(taskActions(file(state,0,capabilities)),["stop-waiting"]);
   assert.deepEqual(taskActions(file(state,0,{target:"desktop"})),[]);
 }
 for (const state of ["saved","failed","canceled"]) {
   assert.deepEqual(taskActions(file(state,0,capabilities)),["dismiss"]);
   assert.deepEqual(taskActions(file(state,0,{target:"desktop"})),[]);
 }
 for (const state of ["saving","waiting","paused","unknown"]) {
   assert.deepEqual(taskActions(file(state,0,capabilities)),[]);
 }
 assert.deepEqual(taskActions(file("failed",0,{...capabilities,retryable:true})),["retry","dismiss"]);
 assert.deepEqual(taskActions(file("failed",0,{...capabilities,available:false})),[]);
 assert.deepEqual(taskActions(file("failed",0,{...capabilities,kind:"job"})),[]);
});

test("desktop actions carry the owning desktop and never use browser download routes",()=>{
 for (const desktop of [undefined,"default","a".repeat(24)]) {
   for (const [state,action,capability] of [
     ["awaiting_file","stop-waiting","canStopWaiting"],
     ["failed","dismiss","canDismiss"],
     ["failed","retry","retryable"],
   ]) {
     const task=file(state,0,{target:"desktop",desktop,[capability]:true});
     assert.deepEqual(taskActionRequest(task,action),{
       path:`/input/files/download-${action}`,
       body:{id:"one",target:"desktop",...(desktop?{desktop}:{})},
     });
   }
 }
 const browser=file("downloading",0,{target:"browser",canPause:true,desktop:"default"});
 assert.deepEqual(taskActionRequest(browser,"cancel"),{path:"/browser/download-cancel",body:{id:"one"}});
 assert.throws(()=>taskActionRequest(browser,"dismiss"),/任务状态已变化/);
});

test("stale cleanup controls cannot act on a completed or exporting task",()=>{
 const pending=file("awaiting_file",0,{target:"desktop",canStopWaiting:true});
 for (const state of ["saving","saved","failed","canceled"]) {
   assert.throws(()=>taskActionRequest({...pending,state},"stop-waiting"),/任务状态已变化/);
 }
 const ended=file("failed",0,{target:"desktop",canDismiss:true});
 for (const state of ["awaiting_file","downloading","saving"]) {
   assert.throws(()=>taskActionRequest({...ended,state},"dismiss"),/任务状态已变化/);
 }
 assert.throws(()=>taskActionRequest(ended,"cancel"),/任务状态已变化/);
 assert.throws(()=>taskActionRequest({...ended,canDismiss:false},"dismiss"),/任务状态已变化/);
});

test("a confirmed dismissal removes only its UUID, preserving same-name and browser tasks",()=>{
 const t=new TaskTracker();
 const failed=file("failed",0,{target:"desktop",canDismiss:true,error:"No file received"});
 const pending=file("awaiting_file",0,{id:"two",target:"desktop",canStopWaiting:true});
 const browser=file("downloading",200,{target:"browser",canPause:true});
 assert.equal(t.update([failed,pending,browser],null,1000).length,3);
 // A failed action leaves the authoritative snapshot unchanged.
 assert.equal(t.update([failed,pending,browser],null,2000).find(task=>task.key==="desktop:one").error,"No file received");
 const remaining=t.update([pending,browser],null,3000);
 assert.deepEqual(remaining.map(task=>task.key).sort(),["browser:one","desktop:two"]);
 assert.equal(t.update([pending,browser],null,20000).length,2);
 assert.equal(t.update([],null,21000).length,0);
});

test("ending a wait transitions to an ended record and a confirmed dismissal removes it",()=>{
 const t=new TaskTracker();
 const pending=file("awaiting_file",0,{target:"desktop",canStopWaiting:true});
 t.update([pending],null,1000);
 const [ended]=t.update([{...pending,state:"canceled",canStopWaiting:false,canDismiss:true}],null,2000);
 assert.equal(ended.state,"canceled");
 assert.deepEqual(taskActions(ended),["dismiss"]);
 assert.equal(t.update([],null,2100).length,0);
 // Removed state must not cause an old ended record to reappear as newly completed.
 assert.equal(t.update([{...ended}],null,2200).length,0);
});
