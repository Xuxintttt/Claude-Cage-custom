import test from "node:test";
import assert from "node:assert/strict";
import * as home from "./workbench-home-state.mjs";

test("recent activity orders catalog timestamps, opens live sessions once, and keeps standalone shells", () => {
  const sessions = [
    { id: "a", title: "Older", updated_at: "2026-04-03T10:00:00Z" },
    { id: "b", title: "Newer", updated_at: "2026-04-03T13:00:00Z" },
  ];
  const tabs = [
    { kind: "browser", id: "web" },
    { kind: "terminal", id: "shell", title: "Console" },
    { kind: "terminal", id: "term", cli_session_id: "b", title: "Opened" },
    { kind: "terminal", id: "ended", cli_session_id: "a", closed: true },
  ];
  assert.deepEqual(home.recentSessions(sessions, tabs).map(row => [row.tab?.id, row.session?.id]), [
    ["term", "b"], [undefined, "a"], ["shell", undefined],
  ]);
});

test("only a running proxy and an open network qualify a selected node as the current exit", () => {
  const node = { id: "n", name: "My node", type: "ssh", ssh_mode: "shared" };
  const proxy = { selected: "n", sources: [{nodes:[node]}], active: true, running: true, selected_ssh_mode: "independent" };
  assert.deepEqual(home.currentExit(proxy, "open"), {node, mode:"independent"});
  assert.equal(home.currentExit(proxy, "closed"), null);
  assert.equal(home.currentExit({...proxy, running:false}, "open"), null);
  assert.equal(home.currentExit({...proxy, selected_ssh_mode: undefined}, "open").mode, "");
});

test("proxy speed needs two valid increasing-time samples and rejects decreasing byte counters", () => {
  const first = { up: 1024, down: 2048, time: 2000 };
  assert.equal(home.trafficRate(null, first), null);
  assert.deepEqual(home.trafficRate(first, {up:2048, down:6144, time:4000}), {up:512, down:2048});
  assert.equal(home.trafficRate(first, {up:12, down:6144, time:4000}), null);
  assert.equal(home.trafficRate(first, {...first, time:1999}), null);
  assert.equal(home.trafficRate(first, {...first, time:10000}), null);
  assert.equal(home.trafficRate(first, {...first, down:undefined, time:4000}), null);
});

test("only current VM observations yield resource usage and allocated disk is not used as consumption", () => {
  const now=12000;
  const data={running:true,cpus:8,configured_disk_bytes:900,observation:{observed_at:new Date(10000).toISOString(),cpu_percent:0,guest:{total_bytes:500,available_bytes:150,disk_used_bytes:30,disk_total_bytes:60}}};
  assert.deepEqual(home.resourceUsage(data,now),{cpu:0,memory:[350,500],disk:[30,60]});
  assert.deepEqual(home.resourceUsage(data,21000),{});
  assert.deepEqual(home.resourceUsage({...data,runtime:"container"},now),{});
  assert.deepEqual(home.resourceUsage({...data,running:false},now),{});
  assert.deepEqual(home.resourceUsage({...data,observation:{...data.observation,guest:{}}},now),{cpu:0});
});

test("download chart keeps only collected samples from the last minute using their real timestamps", () => {
  const history=[{time:100,value:120},{time:1200,value:20},{time:1230,value:30}];
  assert.deepEqual(home.appendTraffic(history,61100,18),[{time:1200,value:20},{time:1230,value:30},{time:61100,value:18}]);
  assert.deepEqual(home.appendTraffic(history,4000,null),[]);
});

test("transit labels follow the applied relay selection and retain unknown hops", () => {
  const p={active:true,running:true,selected:"e",sources:[{nodes:[{id:"r",name:"relay"},{id:"e",name:"exit"}]}],route_hops:[{relay:{},active_node_id:"r"},{node_id:"missing"},{node_id:"e"}]};
  assert.deepEqual(home.transitHops(p,"open"),["relay",null]);
  assert.deepEqual(home.transitHops(p,"closed"),[]);
  assert.deepEqual(home.transitHops({...p,route_hops:[],route:["r","e"]},"open"),["relay"]);
});

test("a blocked or invalid saved route cannot be announced as the live exit", () => {
  const node = {id:"n",name:"node"};
  const p={selected:"n",active:true,running:true,sources:[{nodes:[node]}]};
  assert.equal(home.currentExit({...p,route_error:"invalid route"},"open"),null);
  assert.equal(home.currentExit({...p,sources:[{nodes:[{...node,blocked_reason:"blocked"}]}]},"open"),null);
});
