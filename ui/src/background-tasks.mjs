const active = new Set(["awaiting_file", "downloading", "paused", "saving", "running", "waiting"]);
const knownStates = new Set([...active, "saved", "failed", "canceled"]);
export const taskGroups = [
  {id:"active",label:"进行中"},
  {id:"attention",label:"待处理"},
  {id:"unconfirmed",label:"待确认"},
  {id:"finished",label:"已结束"},
];
export function taskGroup(task) {
  if (task.available === false || ["waiting", "unknown"].includes(task.state)) return "unconfirmed";
  if (["failed", "paused"].includes(task.state)) return "attention";
  if (["saved", "canceled"].includes(task.state)) return "finished";
  return "active";
}
export function taskSource(task) {
  return task.kind === "job" ? "环境维护" : task.target === "desktop" ? "应用保存" : "浏览器下载";
}
export function taskStateLabel(task) {
  if (task.target === "desktop") {
    if (task.state === "downloading") return "应用正在写入文件";
    if (task.state === "saving") return "正在导出文件";
    if (task.state === "saved") return task.localSaved ? "已保存到本机" : "已保存到暂存目录";
    if (task.state === "canceled") return "已结束等待";
  }
  return {
    awaiting_file:"等待应用写入文件",downloading:"正在下载",paused:"已暂停",
    saving:"正在保存",saved:"已完成",failed:"需要处理",canceled:"已取消",
    running:"正在处理",waiting:"等待重新连接确认",unknown:"状态待确认",
  }[task.state] || "状态待确认";
}
// Application file growth is not a measurement of network throughput.
export function showsTaskTransfer(task) {
  return task.target !== "desktop" && ["downloading", "paused", "running"].includes(task.state) && hasTaskTelemetry(task);
}
export function hasTaskTelemetry(task) {
  return Number.isFinite(task.receivedBytes) && task.receivedBytes >= 0;
}
export function taskProgress(task) {
  return hasTaskTelemetry(task) && task.totalBytes > 0 ? Math.max(0, Math.min(100, task.receivedBytes / task.totalBytes * 100)) : null;
}
export function taskActions(task) {
  if (task.kind === "job" || task.available === false) return [];
  const actions=[];
  if (task.target !== "desktop") {
    if (task.state === "downloading" && task.canPause) actions.push("pause", "cancel");
    if ((task.state === "paused" || task.state === "failed") && task.canResume) actions.push("resume");
    if (task.state === "paused") actions.push("cancel");
  }
  if (task.state === "failed" && task.retryable) actions.push("retry");
  if (task.target === "desktop") {
    if (["awaiting_file", "downloading"].includes(task.state) && task.canStopWaiting) actions.push("stop-waiting");
    if (["saved", "failed", "canceled"].includes(task.state) && task.canDismiss) actions.push("dismiss");
  }
  return actions;
}
export function taskActionRequest(task, action) {
  if (!taskActions(task).includes(action)) throw new Error("任务状态已变化，请刷新后重试");
  if (task.target === "desktop") return {
    path: `/input/files/download-${action}`,
    body: {id:task.id,target:"desktop",...(task.desktop ? {desktop:task.desktop} : {})},
  };
  return {path:`/browser/download-${action}`,body:{id:task.id}};
}
export function formatTaskBytes(bytes) {
  if (!Number.isFinite(bytes) || bytes < 0) return "—";
  const units=["B", "KB", "MB", "GB", "TB"];
  let unit=0;
  while (bytes>=1024 && unit<units.length-1) {bytes/=1024;unit++;}
  return `${bytes.toFixed(unit && bytes<100 ? 1 : 0)} ${units[unit]}`;
}
export class TaskTracker {
  constructor() { this.records=new Map(); }
  update(downloads, job, now, downloadsAvailable=true, {includeHistory=false,controllerAvailable=true}={}) {
    const items=downloads.map(item=>{
      const available=controllerAvailable && downloadsAvailable && item.available !== false;
      const state=knownStates.has(item.state) ? item.state : "unknown";
      return {...item,key:`${item.target || "browser"}:${item.id}`,kind:"download",available,
        originalState:item.state,state:!available && active.has(state) ? "waiting" : state};
    });
    if (job?.id) items.unshift({
      ...job,key:`job:${job.id}`,kind:"job",name:job.setup_progress?.label || job.message || "环境维护",
      available:controllerAvailable,
      state:job.running ? controllerAvailable ? "running" : "waiting" : job.error ? "failed" : job.canceled ? "canceled" : "saved",
      receivedBytes:job.setup_progress?.received ?? null,totalBytes:job.setup_progress?.total ?? null,
      speed:job.running && controllerAvailable ? job.setup_progress?.bytes_per_second ?? null : null,
    });
    const keys=new Set(items.map(item=>item.key));
    for (const key of this.records.keys()) if (!keys.has(key)) this.records.delete(key);
    const visible=[];
    for (const item of items) {
      const previous=this.records.get(item.key);
      const record=previous || {state:item.state,bytes:item.receivedBytes,time:now,speed:0,finishedAt:0};
      if (item.kind!=="job") {
        if (item.state!=="downloading" || item.receivedBytes<record.bytes || record.state!=="downloading") {
          record.speed=0; record.bytes=item.receivedBytes; record.time=now;
        } else if (item.receivedBytes>record.bytes) {
          record.speed=now>record.time ? (item.receivedBytes-record.bytes)*1000/(now-record.time) : 0;
          record.bytes=item.receivedBytes; record.time=now;
        } else if (now-record.time>3000) record.speed=0;
        item.speed=item.available && item.target !== "desktop" ? record.speed : null;
      }
      if (active.has(item.state) || item.state==="failed" || item.state==="unknown") record.finishedAt=0;
      else if (previous && previous.state!==item.state) record.finishedAt=now;
      record.state=item.state;
      this.records.set(item.key,record);
      item.sidebarVisible=active.has(item.state) || item.state==="failed" || item.state==="unknown" || (record.finishedAt>0 && now-record.finishedAt<6000);
      if (includeHistory || item.sidebarVisible) visible.push(item);
    }
    return visible.sort((a,b)=>Number(active.has(b.state))-Number(active.has(a.state)));
  }
}
