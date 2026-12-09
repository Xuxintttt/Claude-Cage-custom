import React, { useEffect, useState } from "react";
import { AppWindow, Code2, Globe2, Monitor, Plus, Route, Search, Server, Split, SquareTerminal } from "lucide-react";
import { api } from "./api";
import { activeInterfaceLanguage, useTranslation } from "./interface-language.mjs";
import { Modal } from "./modal";
import { ProjectIcon } from "./project-appearance";
import { orderedProjects, projectAppearance, projectName, tabName } from "./workspace-state.mjs";
import { currentExit, recentSessions, resourceUsage, transitHops } from "./workbench-home-state.mjs";
import { speedLabel, useNetworkTraffic } from "./network-speed";

function ResourceMeter({label, percent, value}) {
  return <div className="studio-meter"><span>{label}</span><span className="meter-track" aria-hidden="true">
    {Number.isFinite(percent) && <i style={{width:`${percent}%`}}/>}
  </span><strong>{value ?? "—"}</strong></div>;
}

function EnvironmentCard({running, visible, system, runtimeLabel, healthy}) {
  const tr = useTranslation();
  const [resources, setResources] = useState(null);
  useEffect(() => {
    if (!running || !visible) return;
    let request, timer, expires, disposed = false;
    const poll = async () => {
      request = new AbortController();
      const timeout = setTimeout(() => request.abort(), 5000);
      try {
        const data = await api("/environment/resources", undefined, undefined, {}, {signal:request.signal});
        if (disposed) return;
        setResources(data);
        clearTimeout(expires);
        const remaining = Date.parse(data?.observation?.observed_at) + 10000 - Date.now();
        if (remaining > 0 && remaining <= 10000) expires = setTimeout(() => setResources(null), remaining);
      } catch {
        if (!disposed) setResources(null);
      } finally {
        clearTimeout(timeout);
        if (!disposed) timer = setTimeout(poll, 4000);
      }
    };
    poll();
    return () => { disposed = true; request.abort(); clearTimeout(timer); clearTimeout(expires); };
  }, [running, visible]);
  const usage = resourceUsage(running && visible ? resources : null);
  const fraction = bytes => bytes && bytes.map(n=>(n / 1073741824).toFixed(1)).join(" / ") + " GiB";
  return <div className="studio-machine">
    <div className="studio-machine-heading"><Monitor size={16}/><strong>{system || tr("Cage 隔离环境")}</strong></div>
    <div className="studio-machine-state"><i className={healthy ? "online" : ""}/>{runtimeLabel}</div>
    <ResourceMeter label="CPU" percent={usage.cpu} value={usage.cpu == null ? null : Math.round(usage.cpu) + "%"}/>
    <ResourceMeter label={tr("内存")} percent={usage.memory && 100 * usage.memory[0]/usage.memory[1]} value={fraction(usage.memory)}/>
    <ResourceMeter label={tr("磁盘")} percent={usage.disk && 100 * usage.disk[0]/usage.disk[1]} value={fraction(usage.disk)}/>
  </div>;
}

function TrafficSummary({rates, history}) {
  const tr = useTranslation();
  const latest = history.at(-1)?.time || 0;
  const max = Math.max(1,...history.map(point=>point.value));
  const points = history.map(({time,value})=>[600*(1-(latest-time)/60000),52-45*value/max]);
  return <div className="studio-traffic">
    {[["下载",rates?.down],["上传",rates?.up]].map(([label,speed])=>{
      const [value,unit] = speedLabel(speed).split(" ");
      return <div className="studio-rate" key={label}><small>{tr(label)}</small><strong>{value}</strong>{unit && <span>{unit}</span>}</div>;
    })}
    <figure><svg viewBox="0 0 600 56" preserveAspectRatio="none" role="img" aria-label={tr("代理下载速度")}>
      <path d="M0 54H600" stroke="currentColor" opacity=".15"/>
      {points.length > 1 && <>
        <polygon points={[...points,[600,54],[points[0][0],54]].map(p=>p.join(",")).join(" ")} fill="currentColor" opacity=".09"/>
        <polyline points={points.map(p=>p.join(",")).join(" ")} fill="none" stroke="currentColor" strokeWidth="1.6" vectorEffect="non-scaling-stroke"/>
      </>}
    </svg><figcaption><span>{tr("60 秒前")}</span><span>{tr("现在")}</span></figcaption></figure>
  </div>;
}

function RouteCard({exit, proxy, network, status, visible, system, runtimeLabel}) {
  const tr = useTranslation();
  const {rates, history} = useNetworkTraffic();
  const transit = transitHops(proxy, network.mode);
  const mode = exit?.mode === "independent" ? tr("独立连接") : exit?.mode === "shared" ? tr("共享连接") : "";
  const connected = Boolean(exit);
  const protocol = exit?.node.type?.toUpperCase();
  const nodeName = exit?.node.name || (proxy?.selected ? tr("出口待确认") : tr(proxy ? "尚未配置代理节点" : "出口待确认"));
  return <section className="studio-route" aria-label={tr("出网路径")}>
    <div className="studio-section-heading"><h2>{tr("出网路径")}</h2><span className="studio-legend"><i/>{tr("下载")}<i/>{tr("上传")}</span></div>
    <div className="studio-diagram">
      <EnvironmentCard key={String(Boolean(status.vm_running)) + String(visible)} running={Boolean(status.vm_running)} visible={visible} system={system} runtimeLabel={runtimeLabel} healthy={connected}/>
      <i className="studio-wire" aria-hidden="true"/>
      <div className="studio-hop"><Split size={17}/><div><strong>Mihomo</strong><small>{proxy?.running ? tr("运行中") : tr(proxy ? "已停止" : "状态未知")}</small></div></div>
      <div className="studio-channel">
        <span>{transit.length ? transit.map(name=>name || tr("状态未知")).join(" → ") : [protocol,mode].filter(Boolean).join(" · ") || tr(network.label)}</span>
        <div className={`studio-packets ${connected ? "connected" : ""}`} aria-hidden="true">
          <i className={connected && rates?.down > 0 ? "traffic-in" : ""}/><i className={connected && rates?.up > 0 ? "traffic-out" : ""}/>
        </div>
        <small>{transit.length ? [protocol,mode].filter(Boolean).join(" · ") : tr(network.label)}</small>
      </div>
      <div className="studio-hop studio-exit"><Server size={17}/><div><strong title={nodeName}>{nodeName}</strong><small>{tr("最终出口")}</small></div></div>
      <i className="studio-wire" aria-hidden="true"/>
      <div className="studio-internet"><span><Globe2 size={16}/></span>{tr("互联网")}</div>
    </div>
    <TrafficSummary rates={rates} history={history}/>
  </section>;
}

export function WorkbenchJump({groups, sessions, tabs, metadata, actions, onProject, onTab, onSession, ready, busy, onClose}) {
  const tr = useTranslation();
  const [query,setQuery] = useState("");
  const entries = [
    ...actions.map(action=>({...action,detail:tr("工作台")})),
    ...groups.map(group=>({title:projectName(group.workspace,groups),detail:tr("项目"),disabled:busy,run:()=>onProject(group.workspace)})),
    ...recentSessions(sessions,tabs).map(({session,tab})=>({
      title:tab ? tabName(tab,metadata,"",tr) : session.title || tr("新会话"),
      detail:[tr("最近会话"),projectName(tab?.workspace || session?.workspace,groups,"")].filter(Boolean).join(" · "),
      disabled:busy || !ready || (!tab && session.running && !session.paused),
      run:()=>tab ? onTab(tab.id) : onSession(session),
    })),
  ];
  const words = query.trim().toLocaleLowerCase().split(/\s+/);
  const matches = entries.filter(({title,detail})=>words.every(word=>(title+" "+detail).toLocaleLowerCase().includes(word)));
  const choose = entry => { if (entry && !entry.disabled) { onClose(); entry.run(); } };
  return <Modal title={tr("搜索或跳转")} onClose={onClose}><div className="studio-jump">
    <label><Search size={17}/><input autoFocus type="search" aria-label={tr("搜索或跳转")} value={query}
      onChange={e=>setQuery(e.target.value)} onKeyDown={e=>{if (e.key==="Enter" && !e.nativeEvent.isComposing) choose(matches.find(item=>!item.disabled));}}/></label>
    <div>{matches.map((entry,index)=><button key={index} type="button" disabled={entry.disabled} onClick={()=>choose(entry)}><strong>{entry.title}</strong><small>{entry.detail}</small></button>)}
      {!matches.length && <p>{tr("无匹配结果")}</p>}
    </div>
  </div></Modal>;
}

export function WorkbenchHome({ status, remote, runtimeLabel, network, proxy, system, visible, sidebarButton, onDesktop,
  onNetwork, primaryAction, children, groups, order, pins, appearances, busy, onProject, onAdd,
  sessions, tabs, metadata, onSession, onTab, sessionError, openingSession }) {
  const tr = useTranslation();
  const [all,setAll] = useState(false);
  const list = orderedProjects(groups.map(g => g.workspace),order,pins);
  const history = recentSessions(sessions,tabs);
  const exit = status.network_error ? null : currentExit(proxy,network.mode);
  const headline = status.ready && exit && !busy ? tr("运行正常，经{0}出网",exit.node.name)
    : status.storage_recovery?.required ? tr("环境存储需要恢复") : status.storage_missing ? tr("环境目录已不存在")
    : busy ? runtimeLabel : !status.vm_running && network.mode === "stopped" ? tr("环境已停止") : runtimeLabel;
  return <div className="studio-home" data-workbench-home="">
    <header className="studio-breadcrumb">{sidebarButton}<span>{tr(remote ? "远程工作区" : "本机工作区")}</span><span aria-hidden="true">/</span><strong>{tr("工作台")}</strong>
      <button onClick={onNetwork}><Route size={15}/>{tr("网络设置")}</button>
    </header>
    <div className="studio-home-scroll"><div className="studio-home-body">
      <header className="studio-title"><div><h1>{headline}</h1><p>{tr("Cage 隔离环境")} · {tr(network.label)}</p></div>
        <div className="studio-actions">{primaryAction}<button className="studio-dark" onClick={onDesktop} disabled={!onDesktop || busy || !status.vm_running || status.storage_recovery?.required}><AppWindow size={16}/>{tr("打开 Claude Desktop")}</button></div>
      </header>
      <div className="studio-recovery">{children}</div>
      <RouteCard proxy={proxy} network={network} status={status} exit={exit} visible={visible} system={system} runtimeLabel={runtimeLabel}/>
      <div className="studio-columns">
        <section className="studio-projects"><div className="studio-section-heading"><h2>{tr("项目")}</h2><button className="text-button" disabled={busy} onClick={onAdd}><Plus size={14}/>{tr("添加项目")}</button></div>
          {list.length ? list.map(path=><button key={path} className="studio-project-card" disabled={busy} title={path} onClick={()=>onProject(path)}>
            <span className="studio-row-icon"><ProjectIcon size={18} icon={projectAppearance(appearances,path).icon}/></span>
            <span className="studio-row-copy"><strong>{projectName(path,groups)}</strong><small>{tr("{0} 个文件夹",groups.find(g=>g.workspace===path)?.folders?.length || 1)}</small></span>
          </button>) : <p className="studio-empty">{tr("打开本地文件夹开始工作")}</p>}
        </section>
        <section className="studio-sessions"><div className="studio-section-heading"><h2>{tr("最近会话")}</h2>
          {history.length > 5 && <button className="text-button" aria-expanded={all} onClick={()=>setAll(v=>!v)}>{tr(all ? "收起显示" : "全部会话")}</button>}</div>
          {(all ? history : history.slice(0,5)).map(({tab,session})=>{
            const date=Date.parse(session?.updated_at);
            const claude=Boolean(session || tab?.terminalKind==="claude");
            const title=tab ? tabName(tab,metadata,"",tr) : session.title || tr("新会话");
            const Icon=claude ? Code2 : SquareTerminal;
            return <div className="studio-session" key={session?.id || tab.id}>
              <span className="studio-row-icon"><Icon size={17}/></span>
              <span className="studio-row-copy"><strong title={title}>{title}</strong><small>{projectName(tab?.workspace || session?.workspace,groups,"")}</small></span>
              <span className="studio-session-tool">{claude ? "Claude Code" : tr("终端")}</span>
              <time dateTime={session?.updated_at}>{Number.isFinite(date) ? new Date(date).toLocaleString(activeInterfaceLanguage(),{month:"short",day:"numeric",hour:"2-digit",minute:"2-digit"}) : ""}</time>
              <button title={title} disabled={busy || !status.vm_running || (!tab && session.running && !session.paused) || (openingSession && openingSession===session?.id)} onClick={()=>tab ? onTab(tab.id) : onSession(session)}>{tr("继续")}</button>
            </div>;
          })}
          {!history.length && <p className="studio-empty">{tr("暂无会话")}</p>}
          {sessionError && <p className="start-error" role="alert">{sessionError}</p>}
        </section>
      </div>
    </div></div>
  </div>;
}
