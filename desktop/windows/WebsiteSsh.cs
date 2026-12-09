using System.Diagnostics;
using System.Net;
using System.Security.Cryptography;
using System.Text;
using System.Text.Json;
using System.Text.RegularExpressions;

namespace Cage.Windows;

internal sealed record WebsiteProfile(string Host, string User, int Port);

internal static class WebsiteSsh
{
    // Called by the native receiver with ExecuteScriptAsync on its captured
    // CoreWebView2. A direct postMessage cannot supply this browser-owned state.
    // Navigation/foreground identity must still match after the asynchronous read.
    internal static async Task<bool> HasCurrentUserActivation(Func<Task<string>> read, Func<bool> isCurrent)
    {
        if (!isCurrent()) return false;
        var active = await read();
        return active == "true" && isCurrent();
    }

    // Only this validated, generated command crosses back into the workbench.
    // It contains no newline, and the UI must insert it without executing it.
    internal static string Command(string profile, bool publicKey)
    {
        if (!Regex.IsMatch(profile, @"\A[a-f0-9]{24}\z"))
            throw new InvalidDataException("网站 SSH 配置标识无效。");
        var root = "~/.ssh/cage-sites/" + profile;
        var key = root + "/id_ed25519";
        return publicKey
            ? $"if test -s {key}.pub; then cat {key}.pub; elif test -e {key}; then ssh-keygen -y -f {key}; else ssh-keygen -t ed25519 -f {key} && cat {key}.pub; fi"
            : $"ssh -F {root}/config website";
    }

    private static string ProfileFile => Path.Combine(Backend.Root, "website-ssh.json");
    private static WebsiteProfile Read()
    {
        try {
            var saved = JsonSerializer.Deserialize<WebsiteProfile>(File.ReadAllText(ProfileFile));
            return saved is { Host: not null, User: not null } ? saved : new("", "", 22);
        }
        catch (Exception e) when (e is IOException or JsonException or UnauthorizedAccessException) { return new("", "", 22); }
    }

    public static async Task<object> Choose(Form owner, CancellationToken token, Func<bool> isCurrentDocument)
    {
        var saved = Read();
        using var dialog = new Form { Text = "Claude-Cage · 网站 SSH", FormBorderStyle = FormBorderStyle.FixedDialog,
            StartPosition = FormStartPosition.CenterParent, ClientSize = new Size(500, 300), AutoScaleMode = AutoScaleMode.Dpi,
            MinimizeBox = false, MaximizeBox = false, ShowInTaskbar = false };
        var host = new TextBox { Text = saved.Host, Width = 320 };
        var user = new TextBox { Text = saved.User, Width = 320 };
        var port = new NumericUpDown { Minimum = 1, Maximum = 65535, Value = Math.Clamp(saved.Port,1,65535), Width = 100 };
        var connection = new Button { Text = "填入连接命令", AutoSize = true, DialogResult = DialogResult.OK };
        var publicKey = new Button { Text = "填入公钥命令", AutoSize = true, DialogResult = DialogResult.Yes };
        var cancel = new Button { Text = "取消", AutoSize = true, DialogResult = DialogResult.Cancel };
        var grid = new TableLayoutPanel { Dock = DockStyle.Fill, Padding = new Padding(18), ColumnCount = 2, RowCount = 5 };
        var info = new Label { Text = "使用 Windows 已信任的服务器指纹。命令仅填入新终端，按 Enter 后执行。设备私钥在隔离环境内生成。", AutoSize = true, MaximumSize = new Size(450,0) };
        grid.Controls.Add(info,0,0); grid.SetColumnSpan(info,2);
        foreach (var (row,label,input) in new (int,string,Control)[] { (1,"网站主机",host),(2,"SSH 用户",user),(3,"端口",port) }) {
            grid.Controls.Add(new Label { Text = label, AutoSize = true, Anchor = AnchorStyles.Left },0,row);
            grid.Controls.Add(input,1,row);
        }
        var buttons = new FlowLayoutPanel { Dock = DockStyle.Fill, AutoSize = true };
        buttons.Controls.AddRange([connection,publicKey,cancel]); grid.Controls.Add(buttons,0,4); grid.SetColumnSpan(buttons,2);
        dialog.Controls.Add(grid); dialog.AcceptButton = connection; dialog.CancelButton = cancel;
        var selected = dialog.ShowDialog(owner);
        if (selected is not (DialogResult.OK or DialogResult.Yes)) return new { canceled = true };
        var site = new WebsiteProfile(host.Text.Trim().ToLowerInvariant(),user.Text.Trim(),(int)port.Value);
        if (!isCurrentDocument()) throw new InvalidOperationException("工作台页面已改变，请重新打开网站 SSH。");
        var prepared = await Prepare(site, token);
        if (!isCurrentDocument()) throw new InvalidOperationException("工作台页面已改变，请重新打开网站 SSH。");
        Directory.CreateDirectory(Backend.Root);
        var tmp = ProfileFile + "." + Guid.NewGuid().ToString("N") + ".tmp";
        try { File.WriteAllText(tmp, JsonSerializer.Serialize(site)); File.Move(tmp, ProfileFile, true); }
        finally { File.Delete(tmp); }
        return new { command = Command(prepared, selected == DialogResult.Yes) };
    }

    public static async Task<string> Prepare(WebsiteProfile site, CancellationToken token)
    {
        ValidateProfile(site);
        var known = Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.UserProfile), ".ssh", "known_hosts");
        if (!File.Exists(known)) throw new IOException("Windows 尚未保存这台服务器的指纹。请先对照服务商提供的主机指纹完成验证。");
        var keygen = Path.Combine(Environment.SystemDirectory, "OpenSSH", "ssh-keygen.exe");
        if (!File.Exists(keygen)) keygen = Path.Combine(AppContext.BaseDirectory, "resources", "runtime", "openssh", "ssh-keygen.exe");
        if (!File.Exists(keygen)) throw new IOException("未找到用于读取可信主机指纹的 OpenSSH 工具。");
        var lookup = site.Port == 22 ? site.Host : $"[{site.Host}]:{site.Port}";
        using var deadline = CancellationTokenSource.CreateLinkedTokenSource(token);
        deadline.CancelAfter(TimeSpan.FromSeconds(25));
        using var proc = Process.Start(Backend.StartInfo(keygen, "-F", lookup, "-f", known)) ?? throw new IOException("无法读取服务器指纹。");
        using var abort = deadline.Token.Register(() => { try { if (!proc.HasExited) proc.Kill(); } catch (InvalidOperationException) { } });
        string text;
        try {
            var errors = Backend.Drain(proc.StandardError, deadline.Token);
            text = await Backend.ReadLimited(proc.StandardOutput,64*1024,deadline.Token);
            await proc.WaitForExitAsync(deadline.Token); await errors;
        } finally {
            if (!proc.HasExited) { proc.Kill(); await proc.WaitForExitAsync(); }
        }
        var pins = TrustedPins(text);
        if (proc.ExitCode != 0 || pins.Count == 0) throw new IOException("Windows 没有该地址与端口的可信主机指纹，请先与服务商核对。");
        var id = Convert.ToHexString(SHA256.HashData(Encoding.UTF8.GetBytes($"{site.Host}\n{site.Port}\n{site.User}")))[..24].ToLowerInvariant();
        var payload = Convert.ToBase64String(JsonSerializer.SerializeToUtf8Bytes(new {id,host=site.Host,user=site.User,port=site.Port,pins}));
        var code = Convert.ToBase64String(Encoding.UTF8.GetBytes(GuestSetup));
        var (exit,data) = await Backend.Json(["run","python3","-c",$"exec(__import__('base64').b64decode('{code}'))",payload],token,TimeSpan.FromSeconds(25));
        if (exit != 0 || data.Text("profile") != id) throw new IOException("隔离终端准备网站 SSH 配置失败。");
        return id;
    }

    internal static void ValidateProfile(WebsiteProfile site)
    {
        if (site.Port is < 1 or > 65535 || string.IsNullOrEmpty(site.Host) || site.Host.Length > 253 || string.IsNullOrEmpty(site.User) ||
            !Regex.IsMatch(site.Host, @"\A[a-zA-Z0-9][a-zA-Z0-9.:\-]*\z") ||
            (Uri.CheckHostName(site.Host) == UriHostNameType.Unknown && !IPAddress.TryParse(site.Host, out _)) ||
            !Regex.IsMatch(site.User, @"\A[a-zA-Z_][a-zA-Z0-9._-]{0,63}\z"))
            throw new InvalidDataException("请填写有效的网站主机、端口和 SSH 用户。");
    }

    internal static List<string> TrustedPins(string text)
    {
        var pins = new List<string>();
        foreach (var line in text.Split('\n',StringSplitOptions.RemoveEmptyEntries | StringSplitOptions.TrimEntries)) {
            if (line.StartsWith('#')) continue;
            if (line.StartsWith('@')) throw new IOException("这台服务器有撤销或证书标记，请先核对 Windows 主机信任记录。");
            var parts = Regex.Split(line,@"\s+");
            if (parts.Length >= 3 && Regex.IsMatch(parts[1],@"\A(?:ssh-ed25519|ssh-rsa|ecdsa-sha2-nistp(?:256|384|521))\z") &&
                Regex.IsMatch(parts[2],@"\A[A-Za-z0-9+/]{32,8192}={0,2}\z")) pins.Add(parts[1]+" "+parts[2]);
        }
        return pins;
    }

    private const string GuestSetup = """"
        import base64,json,os,pathlib,stat,sys,tempfile
        p=json.loads(base64.b64decode(sys.argv[1]))
        base=pathlib.Path.home()/'.ssh'
        d=base/'cage-sites'/p['id']
        for folder in (base,d.parent,d):
            folder.mkdir(mode=0o700,exist_ok=True)
            st=folder.lstat()
            if not stat.S_ISDIR(st.st_mode) or st.st_uid!=os.getuid() or st.st_mode & 0o022:
                raise SystemExit('unsafe SSH directory')
        def write(name, data):
            fd,tmp=tempfile.mkstemp(dir=d)
            try:
                with os.fdopen(fd,'w') as stream: stream.write(data)
                os.replace(tmp,d/name)
            finally:
                if os.path.exists(tmp): os.unlink(tmp)
        # Pin files by content so concurrent readers see a consistent config on rotation.
        import hashlib
        keys=''.join('cage-website '+key+'\n' for key in sorted(set(p['pins'])))
        known='host-'+hashlib.sha256(keys.encode()).hexdigest()[:24]
        write(known,keys)
        conf=f"""Host website
          HostName {p['host']}
          User {p['user']}
          Port {p['port']}
          HostKeyAlias cage-website
          UserKnownHostsFile "{d/known}"
          GlobalKnownHostsFile /dev/null
          IdentityFile "{d/'id_ed25519'}"
          IdentitiesOnly yes
          IdentityAgent none
          StrictHostKeyChecking yes
          UpdateHostKeys no
          PreferredAuthentications publickey
          PasswordAuthentication no
          KbdInteractiveAuthentication no
          ForwardAgent no
          ForwardX11 no
          ClearAllForwardings yes
          ConnectTimeout 8
        """
        write('config',conf)
        print(json.dumps({'profile':p['id']}))
        """";
}
