package workbench

import (
	"context"
	"errors"
	"time"

	"github.com/Lee-xeo/Claude-Cage/internal/managedproxy"
)

var resumeAppliedProxyCore = managedproxy.StartApplied

// A manual recheck may resume a stopped core, but it may not apply a new node or
// grant networking. The ordinary safety check that follows is the only grant
// path. Automatic checks deliberately do not enter this recovery step.
func (s *Server) recoverProxyForManualCheck() (returned error) {
	if !s.vmRunning() {
		return nil // The existing attach/check path reports a stopped environment.
	}
	ctx, cancel := context.WithTimeout(s.operationContext(), 35*time.Second)
	defer cancel()
	s.mu.Lock()
	paused, closing, generation := s.networkPaused, s.closing, s.safety.pauseVersion
	s.mu.Unlock()
	if paused || closing {
		return context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	cfg, err := loadConfig(s.configPath)
	if err == nil {
		err = cfg.RequireManagedProxy(s.profile)
	}
	if err != nil {
		return errors.Join(err, s.closeProxyGate("代理配置未确认，外网保持关闭"))
	}
	p, err := managedproxy.Load(s.profile)
	if err != nil {
		return errors.Join(err, s.closeProxyGate("代理配置无法读取，外网保持关闭"))
	}
	if p.Selected == "" || p.Endpoint() != cfg.ProxyURL || p.Revision != cfg.ProxyRevision || proxyDNSOutdated(p, cfg) {
		return errors.Join(errors.New("已应用的代理配置不一致，请核对后重新应用；外网保持关闭"), s.closeProxyGate("代理配置不一致，外网保持关闭"))
	}
	checkCtx, checkCancel := context.WithTimeout(ctx, 2*time.Second)
	running := proxyInterfaceCoreRunning(checkCtx, s.profile, p)
	checkCancel()
	if err := ctx.Err(); err != nil {
		return err
	}
	if running {
		return nil
	}

	// Revoke the previous report/lease before any core is started. This also
	// cancels the previous check, so register our startup cancellation afterward.
	if err := s.closeProxyGate("正在恢复已应用的代理核心，完整检查通过前外网保持关闭"); err != nil {
		return err
	}
	s.mu.Lock()
	if s.networkPaused || s.closing || s.safety.pauseVersion != generation || ctx.Err() != nil {
		s.mu.Unlock()
		return context.Canceled
	}
	s.checkCancel = cancel
	s.safety.Report = nil
	s.safety.VerifiedAt = time.Time{}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.checkCancel = nil
		s.mu.Unlock()
	}()
	s.invalidateProxyBindingCheck()
	s.setMessage("正在启动已应用的代理核心，检查通过前外网保持关闭…")
	if err := resumeAppliedProxyCore(ctx, s.profile, p); err != nil {
		return err
	}
	s.mu.Lock()
	interrupted := s.networkPaused || s.closing || s.safety.pauseVersion != generation
	s.mu.Unlock()
	if interrupted || ctx.Err() != nil {
		// A pause may arrive immediately after the core's readiness reply. Only
		// this branch started it, and the operation lock excludes another start.
		return errors.Join(context.Canceled, stopProxyCore(s.profile))
	}
	return nil
}
