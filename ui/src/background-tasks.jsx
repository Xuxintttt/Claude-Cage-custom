import React, {useEffect, useRef, useState} from "react";
import {createPortal} from "react-dom";
import {ArrowDownToLine, ArrowRight, Check, CircleAlert, Clock3, Package, Pause, Play, RefreshCw, RotateCcw, X} from "lucide-react";
import {api} from "./api";
import {assertConnection, getClientContext} from "./client-context.mjs";
import {Modal} from "./modal";
import {saveDownload} from "./browser-downloads";
import {TaskTracker, taskProgress, taskActions, taskActionRequest, formatTaskBytes, taskGroups, taskGroup, taskSource, taskStateLabel, showsTaskTransfer} from "./background-tasks.mjs";
import "./background-tasks.css";

const actionLabels={pause:"暂停",resume:"继续下载",cancel:"取消下载",retry:"重试保存","stop-waiting":"结束等待",dismiss:"清除记录"};
const actionIcons={pause:Pause,resume:Play,cancel:X,retry:RotateCcw,"stop-waiting":X,dismiss:X};
function TaskDetails({task,compact=false}) {
  const progress=taskProgress(task), transfer=showsTaskTransfer(task);
  return <div className="background-task-info">
    <strong title={task.name}>{task.name || "未命名任务"}</strong>
    <div className="background-task-meta"><span className="background-task-source">{taskSource(task)}</span><span>{taskStateLabel(task)}</span></div>
    {transfer && <><progress aria-label={`${task.name} 进度`} max="100" value={progress ?? undefined}/><small>{progress!==null && `${Math.floor(progress)}% · `}{formatTaskBytes(task.receivedBytes)}{task.totalBytes>0 && ` / ${formatTaskBytes(task.totalBytes)}`}{task.state!=="paused" && Number.isFinite(task.speed) && ` · ${formatTaskBytes(task.speed)}/s`}</small></>}
    {task.available===false && !compact && <small>这是上次收到的状态。刷新确认后才能操作。</small>}
    {task.state==="unknown" && !compact && <small>暂时无法识别此任务的状态，请刷新确认。</small>}
    {task.error && (compact ? <span className="background-task-error compact">{task.error}</span> : <details className="background-task-error"><summary>查看失败原因</summary><p>{task.error}</p></details>)}
    {!compact && task.path && <small className="background-task-path">{task.path}</small>}
  </div>;
}
function TaskIcon({task}) {
  const Icon=taskGroup(task)==="unconfirmed" ? Clock3 : task.state==="failed" ? CircleAlert : task.state==="saved" ? Check : task.kind==="job" ? Package : ArrowDownToLine;
  return <Icon size={18} aria-hidden="true"/>;
}
export function BackgroundTasks({downloads=[],job=null,ready=false,downloadsAvailable=ready,controllerAvailable=true,onRefresh,onStatus,onJobOpen,portalTarget=null}) {
  const connection=getClientContext().connection_id;
  const tracker=useRef({connection,model:new TaskTracker()});
  if (tracker.current.connection!==connection) tracker.current={connection,model:new TaskTracker()};
  const [,tick]=useState(0),[open,setOpen]=useState(false),[busy,setBusy]=useState("");
  const [error,setError]=useState(""),[refreshing,setRefreshing]=useState(false),[lastRefresh,setLastRefresh]=useState(null);
  useEffect(()=>{const timer=setInterval(()=>tick(n=>n+1),1000);return()=>clearInterval(timer);},[]);
  useEffect(()=>{setOpen(false);setError("");setBusy("");setRefreshing(false);setLastRefresh(null);},[connection]);
  const items=tracker.current.model.update(downloads,job,Date.now(),downloadsAvailable,{includeHistory:true,controllerAvailable});
  const previews=items.filter(task=>task.sidebarVisible);
  const groups=taskGroups.map(group=>({...group,items:items.filter(task=>taskGroup(task)===group.id)}));
  const pending=items.filter(task=>taskGroup(task)!=="finished").length;
  const dismissible=items.filter(task=>taskActions(task).includes("dismiss"));
  const disabled=!!busy || refreshing || !controllerAvailable || !onRefresh;
  const refresh=async()=>{
    if (!onRefresh) throw new Error("刷新服务暂不可用");
    setRefreshing(true);
    try {await onRefresh();assertConnection(connection);setLastRefresh(Date.now());}
    finally {if (getClientContext().connection_id===connection) setRefreshing(false);}
  };
  const manualRefresh=async()=>{
    setError("");
    try {await refresh();}
    catch (failure) {if (getClientContext().connection_id===connection) setError(`刷新未完成：${failure.message}`);}
  };
  const act=async(task,action)=>{
    if (disabled || !downloadsAvailable || task.available===false) return;
    setBusy(task.key);setError("");
    let failureMessage="",submitted=false;
    try {
      assertConnection(connection);
      if (action==="save") await saveDownload(task);
      else {const request=taskActionRequest(task,action);await api(request.path,request.body);}
      assertConnection(connection);submitted=true;
    } catch (failure) {failureMessage=failure.message;}
    try {await refresh();}
    catch (failure) {failureMessage=[failureMessage,`${submitted ? "操作已返回，但状态刷新失败" : "状态刷新失败"}：${failure.message}`].filter(Boolean).join("；");}
    if (getClientContext().connection_id===connection) {
      setBusy("");setError(failureMessage);
      if (failureMessage) onStatus?.(failureMessage,"error");
    }
  };
  const clearFinished=async()=>{
    if (disabled) return;
    setBusy("clear-finished");setError("");
    const failures=[];
    for (const task of dismissible) {
      try {assertConnection(connection);const request=taskActionRequest(task,"dismiss");await api(request.path,request.body);}
      catch (failure) {failures.push(`${task.name}：${failure.message}`);if (getClientContext().connection_id!==connection) break;}
    }
    try {await refresh();}
    catch (failure) {failures.push(`清退已提交，但状态刷新失败：${failure.message}`);}
    if (getClientContext().connection_id===connection) {setBusy("");setError(failures.join("；"));}
  };
  const view=<>
    <section className={`background-tasks${pending ? " has-tasks" : ""}`} aria-label="后台任务">
      <button className="background-tasks-heading" onClick={()=>setOpen(true)} aria-haspopup="dialog">
        <strong>后台任务</strong>{pending>0 && <span>{pending}</span>}<ArrowRight size={17}/>
      </button>
      {previews.slice(0,2).map(task=><button key={task.key} className="background-task-preview" onClick={()=>setOpen(true)}><TaskIcon task={task}/><TaskDetails task={task} compact/></button>)}
      <button className="background-tasks-more" onClick={()=>setOpen(true)}>{items.length ? `查看全部 ${items.length} 条记录` : "查看任务与记录"}</button>
    </section>
    {open && <Modal title="后台任务" wide onClose={()=>setOpen(false)}>
      <div className="background-tasks-detail">
        <div className="background-tasks-toolbar">
          <div className="background-task-actions">
            <button disabled={!!busy || refreshing || !onRefresh} onClick={manualRefresh}><RefreshCw className={refreshing ? "task-refresh-spinning" : ""} size={15}/>{refreshing ? "正在刷新…" : "刷新任务"}</button>
            <button disabled={disabled || !dismissible.length} onClick={clearFinished}>{busy==="clear-finished" ? "正在清退…" : `清除已结束记录${dismissible.length ? `（${dismissible.length}）` : ""}`}</button>
          </div>
          <p className="background-tasks-refresh-status" role="status">{refreshing ? "正在核对环境任务、浏览器下载和应用保存…" : lastRefresh ? `最近完整刷新 ${new Date(lastRefresh).toLocaleTimeString([], {hour:"2-digit",minute:"2-digit",second:"2-digit"})}` : "状态自动更新；手动刷新可重新核对全部来源。"}</p>
          <div className="background-task-counts">{groups.map(group=><span key={group.id} data-group={group.id}>{group.label}<b>{group.items.length}</b></span>)}</div>
          {!controllerAvailable && <p className="background-task-error" role="status">后台连接中断，已暂停任务操作。可点击刷新重新确认。</p>}
          {error && <p role="alert" className="background-task-error">{error}</p>}
        </div>
        {!items.length && <div className="background-tasks-empty"><Check size={26}/><strong>当前没有待处理任务</strong><p>浏览器下载、应用保存和环境维护记录会显示在这里。</p></div>}
        {groups.filter(group=>group.items.length).map(group=><section key={group.id} className="background-task-group" aria-label={group.label}>
          <h3>{group.label}<span>{group.items.length}</span></h3>
          {group.items.map(task=><article key={task.key} className="background-task-row" data-task-id={task.id} data-group={group.id}><TaskIcon task={task}/><div className="background-task-main"><TaskDetails task={task}/>
            <div className="background-task-actions">
              {taskActions(task).map(action=>{const Icon=actionIcons[action];return <button key={action} disabled={disabled} onClick={()=>act(task,action)}><Icon size={14}/>{busy===task.key ? "处理中…" : action==="resume" && task.state==="failed" ? "重试下载" : actionLabels[action]}</button>;})}
              {task.kind==="download" && (task.state==="saved" || (task.target!=="desktop" && task.retryable)) && <button disabled={disabled || !task.available} onClick={()=>act(task,"save")}>另存为…</button>}
              {task.kind==="job" && onJobOpen && <button onClick={()=>{setOpen(false);onJobOpen();}}>查看环境任务</button>}
            </div>
            {taskActions(task).includes("stop-waiting") && <p className="background-task-note">结束等待只停止跟踪此保存请求，文件会保留，应用继续运行。</p>}
            {taskActions(task).includes("dismiss") && <p className="background-task-note">清除记录后，已经保存的文件会保留。</p>}
            {task.kind==="download" && task.state==="failed" && !task.retryable && !task.canResume && <p className="background-task-note">请返回{task.target==="desktop" ? "原应用" : "原网页"}重新下载。</p>}
          </div></article>)}
        </section>)}
        <p className="background-tasks-footnote">任务数包含保存请求与维护记录，不等于系统进程数。已结束记录会保留在此处；“清除”仅处理后端允许清退的记录。</p>
      </div>
    </Modal>}
  </>;
  return portalTarget ? createPortal(view,portalTarget) : view;
}
