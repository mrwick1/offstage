// Run a plan of single actions on the human's desktop through the native UIA
// client (UIA3) or window messages, with one focus fix per step.
// Usage: act <plan.json> <out.jsonl>. Each step waits gap_ms first, so the
// human stand-in can take the focus back. Times are Unix milliseconds.
using System.Runtime.InteropServices;
using System.Text.Json;
using System.Text.RegularExpressions;
using FlaUI.Core.AutomationElements;
using FlaUI.UIA3;

record Step(string label, string win, string id, string name, string type, string method, string fix, string value, string read_id, int repeat, int gap_ms);

static class Program
{
    [DllImport("user32.dll")] static extern IntPtr GetWindowLongPtr(IntPtr h, int i);
    [DllImport("user32.dll")] static extern IntPtr SetWindowLongPtr(IntPtr h, int i, IntPtr v);
    [DllImport("user32.dll")] static extern bool EnableWindow(IntPtr h, bool on);
    [DllImport("user32.dll")] static extern bool PostMessage(IntPtr h, uint m, IntPtr w, IntPtr l);
    [DllImport("user32.dll")] static extern IntPtr SendMessageTimeout(IntPtr h, uint m, IntPtr w, IntPtr l, uint f, uint t, out IntPtr r);

    const int GWL_EXSTYLE = -20;
    const long WS_EX_NOACTIVATE = 0x08000000;

    static long Now() => DateTimeOffset.UtcNow.ToUnixTimeMilliseconds();

    static int Main(string[] args)
    {
        var plan = JsonSerializer.Deserialize<List<Step>>(File.ReadAllText(args[0]));
        using var outf = new StreamWriter(args[1]) { AutoFlush = true };
        using var auto = new UIA3Automation();
        var cf = auto.ConditionFactory;
        foreach (var s in plan)
        {
            for (int i = 0; i < Math.Max(1, s.repeat); i++)
            {
                Thread.Sleep(s.gap_ms);
                long t0 = Now(), tCall = 0, tEnd = 0;
                string err = "", read = "";
                IntPtr top = IntPtr.Zero;
                IntPtr oldStyle = IntPtr.Zero;
                try
                {
                    var win = auto.GetDesktop().FindAllChildren().FirstOrDefault(w => Regex.IsMatch(w.Name ?? "", s.win))
                        ?? throw new Exception("no window");
                    top = win.Properties.NativeWindowHandle.ValueOrDefault;
                    AutomationElement el = s.id != null ? win.FindFirstDescendant(cf.ByAutomationId(s.id))
                        : s.name != null ? win.FindFirstDescendant(cf.ByName(s.name))
                        : s.type != null ? win.FindFirstDescendant(cf.ByControlType(Enum.Parse<FlaUI.Core.Definitions.ControlType>(s.type)))
                        : win;
                    if (el == null) throw new Exception("no element");
                    if (s.fix == "noactivate") { oldStyle = GetWindowLongPtr(top, GWL_EXSTYLE); SetWindowLongPtr(top, GWL_EXSTYLE, (IntPtr)((long)oldStyle | WS_EX_NOACTIVATE)); }
                    if (s.fix == "disable") EnableWindow(top, false);
                    tCall = Now();
                    var h = el.Properties.NativeWindowHandle.ValueOrDefault;
                    switch (s.method)
                    {
                        case "lookup": break;
                        case "invoke": el.Patterns.Invoke.Pattern.Invoke(); break;
                        case "legacy": el.Patterns.LegacyIAccessible.Pattern.DoDefaultAction(); break;
                        case "set": el.Patterns.Value.Pattern.SetValue(s.value); break;
                        case "select": el.Patterns.SelectionItem.Pattern.Select(); break;
                        case "bmclick": SendMessageTimeout(h, 0x00F5, IntPtr.Zero, IntPtr.Zero, 2, 2000, out _); break;
                        case "wmchar": foreach (var c in s.value) PostMessage(h, 0x0102, (IntPtr)c, (IntPtr)1); break;
                        default: throw new Exception("unknown method " + s.method);
                    }
                    tEnd = Now();
                    Thread.Sleep(400); // a late activation still counts for this step
                    if (s.read_id != null) read = win.FindFirstDescendant(cf.ByAutomationId(s.read_id))?.Name ?? "";
                    else read = win.Name;
                }
                catch (Exception e) { err = e.GetType().Name + ": " + e.Message; }
                finally
                {
                    if (s.fix == "noactivate" && top != IntPtr.Zero) SetWindowLongPtr(top, GWL_EXSTYLE, oldStyle);
                    if (s.fix == "disable" && top != IntPtr.Zero) EnableWindow(top, true);
                }
                outf.WriteLine(JsonSerializer.Serialize(new { s.label, s.method, s.fix, trial = i, t0, t_call = tCall, t_end = tEnd, t_done = Now(), top = top.ToString("x"), err, read }));
            }
        }
        return 0;
    }
}
