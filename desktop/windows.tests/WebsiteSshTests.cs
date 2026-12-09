using Cage.Windows;

internal static class WebsiteSshTests
{
    public static void Run()
    {
        var count = 0;
        void Check(bool ok) { count++; if (!ok) throw new Exception("Website SSH assertion failed"); }
        void Reject(Action action) {
            count++;
            try { action(); } catch (Exception error) when (error is IOException or InvalidDataException) { return; }
            throw new Exception("Unsafe website SSH input was accepted");
        }
        foreach (var site in new[] {
            new WebsiteProfile("example.com", "deploy", 22),
            new WebsiteProfile("203.0.113.9", "user-name", 2222),
            new WebsiteProfile("2001:db8::1", "deploy", 22),
        }) { WebsiteSsh.ValidateProfile(site); count++; }
        foreach (var site in new[] {
            new WebsiteProfile("example.com\nProxyCommand evil", "deploy", 22),
            new WebsiteProfile("-oProxyCommand=evil", "deploy", 22),
            new WebsiteProfile("example.com", "user; touch /tmp/x", 22),
            new WebsiteProfile("example.com", "-root", 22),
            new WebsiteProfile("example.com", "deploy", 0),
            new WebsiteProfile("example.com", "deploy", 65536),
        }) Reject(() => WebsiteSsh.ValidateProfile(site));
        const string profile = "0123456789abcdef01234567";
        Check(WebsiteSsh.Command(profile, false) == "ssh -F ~/.ssh/cage-sites/0123456789abcdef01234567/config website");
        Check(!WebsiteSsh.Command(profile, true).Any(char.IsControl));
        Check(WebsiteSsh.Command(profile, true).Contains("ssh-keygen -t ed25519"));
        foreach (var bad in new[] { "", "../../etc", profile + "\n", profile + ";id", profile.ToUpperInvariant() })
            Reject(() => WebsiteSsh.Command(bad, false));
        var key = Convert.ToBase64String(new byte[32]);
        var pins = WebsiteSsh.TrustedPins("# Host example.com found: line 1\nexample.com ssh-ed25519 " + key + "\n");
        Check(pins.SequenceEqual(new[] { "ssh-ed25519 " + key }));
        Check(WebsiteSsh.TrustedPins("example.com unsupported " + key).Count == 0);
        Reject(() => WebsiteSsh.TrustedPins("@revoked example.com ssh-ed25519 " + key));
        Reject(() => WebsiteSsh.TrustedPins("@cert-authority example.com ssh-ed25519 " + key));

        // Exercise the host receiver's asynchronous authorization predicate, not
        // the JavaScript wrapper (direct WebView messages can bypass that).
        var receiver = typeof(WebsiteSsh).GetMethod("HasCurrentUserActivation", System.Reflection.BindingFlags.Static | System.Reflection.BindingFlags.NonPublic);
        Check(receiver != null);
        bool Authorized(Func<Task<string>> read, Func<bool> current) =>
            ((Task<bool>)receiver!.Invoke(null, [read, current])!).GetAwaiter().GetResult();
        var reads = 0;
        Check(!Authorized(() => { reads++; return Task.FromResult("true"); }, () => false));
        Check(reads == 0);
        Check(!Authorized(() => Task.FromResult("false"), () => true));
        Check(!Authorized(() => Task.FromResult("\"true\""), () => true));
        Check(Authorized(() => Task.FromResult("true"), () => true));
        var currentDocument = true;
        Check(!Authorized(() => { currentDocument = false; return Task.FromResult("true"); }, () => currentDocument));
        Console.WriteLine($"Website SSH: {count} assertions passed without reading real host keys or running SSH.");
    }
}
