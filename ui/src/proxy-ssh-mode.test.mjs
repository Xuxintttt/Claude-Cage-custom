import test from "node:test";
import assert from "node:assert/strict";
import { sshModeState, sshModeSavePayload } from "./proxy-ssh-mode.mjs";

test("saved pending independent mode does not pretend to be active", () => {
 const state = sshModeState({type:"ssh",ssh_mode:"independent",ssh_mode_applied:"shared",ssh_mode_pending:true});
 assert.equal(state.value,"independent"); assert.equal(state.applied,"shared"); assert.equal(state.pending,true);
});
test("absent runtime evidence remains unknown, and non SSH has no editor", () => {
 assert.equal(sshModeState({type:"ssh",ssh_mode:"independent"}).applied,"");
 assert.equal(sshModeState({type:"socks5"}),null);
});
test("unsaved draft is separate, payload is source scoped and secret free", () => {
 const node={type:"ssh",id:"node",sourceID:"source",ssh_mode:"shared",ssh_mode_applied:"shared",password:"never-send"};
 assert.equal(sshModeState(node,"independent").dirty,true);
 assert.deepEqual(sshModeSavePayload(node,"independent"),{id:"source",node_id:"node",ssh_mode:"independent"});
 assert.throws(()=>sshModeSavePayload(node,"invalid"));
});
