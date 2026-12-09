using Cage.Windows;

internal static class CustomProfileTests
{
    public static void Run()
    {
        var app = Path.Combine(Path.GetTempPath(), "cage-custom-fixture");
        var user = Path.Combine(Path.GetTempPath(), "cage-user-fixture");
        var custom = Backend.ResolveConfigPath(app, user, null, false, true);
        if (custom != Path.Combine(app, "Profile", "config.json")) throw new Exception("Custom build did not isolate its profile");
        if (Backend.ResolveConfigPath(app, user, null, false, false) != Path.Combine(user, ".claude-cage", "config.json"))
            throw new Exception("Normal profile default changed");
        var selected = Path.Combine(app, "acceptance", "config.json");
        if (Backend.ResolveConfigPath(app, user, selected, false, true) != selected)
            throw new Exception("Explicit acceptance profile was ignored");
        var callbacks = 0;
        using var updater = new AppUpdater(_ => callbacks++, () => throw new Exception("Custom build quit for an update"),
            () => throw new Exception("Custom build connected for an update"),
            readPublisher: () => throw new Exception("Custom build probed a publisher"),
            canUpgradeUnsigned: () => throw new Exception("Custom build checked official installation"), customBuild: () => true);
        foreach (var operation in new[] { "check", "install", "complete", "status" }) {
            var state = updater.Handle(operation);
            if (state["phase"] as string != "manual" || updater.Installing) throw new Exception("Custom updater was not disabled");
        }
        updater.MarkReady();
        if (callbacks != 4) throw new Exception("Unexpected custom update side effect");
        Console.WriteLine("Custom profile: explicit/default isolation and 4 update operations passed without filesystem or network access.");
    }
}
