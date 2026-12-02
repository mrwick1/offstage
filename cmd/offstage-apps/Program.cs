// offstage-apps reads and drives native Windows apps for offstage.exe.
// It reads one JSON request per line on stdin and writes one JSON reply per
// line on stdout. Requests:
//   {"op":"tree","hwnds":[...]}        the UIA control view of each window
//   {"op":"do","key":K,"act":A,...}    an action on a node of the last tree
//   {"op":"shot","hwnd":H,"path":P}    a PNG of the window through WGC
// A reply is {"error":"..."} on failure. Actions never take the foreground:
// the top-level window carries WS_EX_NOACTIVATE during each one (spike M2).
using System.Runtime.InteropServices;
using System.Text.Json;
using System.Text.Json.Nodes;
using FlaUI.Core;
using FlaUI.Core.AutomationElements;
using FlaUI.Core.Definitions;
using FlaUI.Core.Identifiers;
using FlaUI.UIA3;
using Windows.Graphics.Capture;
using Windows.Graphics.DirectX;
using Windows.Graphics.DirectX.Direct3D11;
using Windows.Graphics.Imaging;
using Windows.Storage.Streams;
using WinRT;

[ComImport, Guid("3628E81B-3CAC-4C60-B7F4-23CE0E0C3356"), InterfaceType(ComInterfaceType.InterfaceIsIUnknown)]
interface IGraphicsCaptureItemInterop
{
    IntPtr CreateForWindow(IntPtr window, ref Guid iid);
    IntPtr CreateForMonitor(IntPtr monitor, ref Guid iid);
}

[StructLayout(LayoutKind.Sequential)]
struct RECT { public int Left, Top, Right, Bottom; }

class Unsupported(string msg) : Exception(msg);

static class Program
{
    [DllImport("user32.dll")] static extern IntPtr GetWindowLongPtr(IntPtr h, int i);
    [DllImport("user32.dll")] static extern IntPtr SetWindowLongPtr(IntPtr h, int i, IntPtr v);
    [DllImport("user32.dll")] static extern bool PostMessage(IntPtr h, uint m, IntPtr w, IntPtr l);
    [DllImport("user32.dll")] static extern bool GetWindowRect(IntPtr h, out RECT r);
    [DllImport("dwmapi.dll")] static extern int DwmGetWindowAttribute(IntPtr h, int attr, out RECT r, int size);
    [DllImport("d3d11.dll")]
    static extern int D3D11CreateDevice(IntPtr adapter, int driverType, IntPtr software, uint flags,
        IntPtr levels, uint n, uint sdk, out IntPtr device, out int level, out IntPtr ctx);
    [DllImport("d3d11.dll")] static extern int CreateDirect3D11DeviceFromDXGIDevice(IntPtr dxgi, out IntPtr inspectable);

    const int GWL_EXSTYLE = -20;
    const long WS_EX_NOACTIVATE = 0x08000000;
    const uint WM_CHAR = 0x0102;
    const int MaxNodes = 5000;

    static readonly UIA3Automation auto = new();
    // The elements of the last tree, by key, for "do".
    static Dictionary<string, (AutomationElement el, IntPtr top)> elements = new();
    static IDirect3DDevice device;

    static int Main()
    {
        string line;
        while ((line = Console.In.ReadLine()) != null)
        {
            JsonNode reply;
            try
            {
                var req = JsonNode.Parse(line).AsObject();
                reply = (string)req["op"] switch
                {
                    "tree" => Tree(req["hwnds"].AsArray().Select(h => (IntPtr)(long)h).ToList()),
                    "do" => Do(req),
                    "shot" => Shot((IntPtr)(long)req["hwnd"], (string)req["path"]),
                    var op => throw new Exception($"unknown op {op}"),
                };
            }
            catch (Unsupported e) { reply = new JsonObject { ["error"] = e.Message, ["unsupported"] = true }; }
            catch (Exception e) { reply = new JsonObject { ["error"] = e.GetType().Name + ": " + e.Message }; }
            Console.Out.WriteLine(reply.ToJsonString());
            Console.Out.Flush();
        }
        return 0;
    }

    // Origin is the top-left of the window as WGC captures it: the extended
    // frame bounds, without the invisible resize border.
    static RECT Origin(IntPtr h)
    {
        if (DwmGetWindowAttribute(h, 9, out var r, Marshal.SizeOf<RECT>()) != 0) GetWindowRect(h, out r);
        return r;
    }

    static JsonNode Tree(List<IntPtr> hwnds)
    {
        // A live walk: a cached subtree stops at the content of a packaged
        // app, which another process provides.
        var next = new Dictionary<string, (AutomationElement, IntPtr)>();
        var nodes = new JsonArray();
        foreach (var h in hwnds) Walk(auto.FromHandle(h), "", h, Origin(h), nodes, next);
        elements = next;
        return new JsonObject { ["nodes"] = nodes, ["truncated"] = nodes.Count >= MaxNodes };
    }

    static T Get<T>(AutomationElement el, PropertyId p, T fallback)
    {
        try { return el.FrameworkAutomationElement.TryGetPropertyValue<T>(p, out var v) ? v : fallback; }
        catch { return fallback; }
    }

    static void Walk(AutomationElement el, string parent, IntPtr top, RECT o, JsonArray nodes,
        Dictionary<string, (AutomationElement, IntPtr)> next)
    {
        if (nodes.Count >= MaxNodes) return;
        var lib = auto.PropertyLibrary;
        var rid = Get<int[]>(el, lib.Element.RuntimeId, null);
        var key = top.ToInt64().ToString("x") + ":" + (rid == null ? nodes.Count.ToString() : string.Join(".", rid));
        next[key] = (el, top);
        var ct = Get(el, lib.Element.ControlType, ControlType.Custom);
        var r = Get(el, lib.Element.BoundingRectangle, System.Drawing.Rectangle.Empty);
        var states = new JsonArray();
        if (Get(el, lib.Element.HasKeyboardFocus, false)) states.Add("focused");
        if (!Get(el, lib.Element.IsEnabled, true)) states.Add("disabled");
        if (Get(el, lib.PatternAvailability.IsTogglePatternAvailable, false) && Get(el, lib.Toggle.ToggleState, ToggleState.Off) == ToggleState.On) states.Add("checked");
        if (Get(el, lib.PatternAvailability.IsExpandCollapsePatternAvailable, false))
        {
            var s = Get(el, lib.ExpandCollapse.ExpandCollapseState, ExpandCollapseState.LeafNode);
            if (s == ExpandCollapseState.Expanded || s == ExpandCollapseState.PartiallyExpanded) states.Add("expanded");
        }
        if (Get(el, lib.PatternAvailability.IsSelectionItemPatternAvailable, false) && Get(el, lib.SelectionItem.IsSelected, false)) states.Add("selected");
        string value = "", range = "";
        if (Get(el, lib.PatternAvailability.IsValuePatternAvailable, false))
        {
            value = Get(el, lib.Value.Value, "");
            if (Get(el, lib.Value.IsReadOnly, false)) states.Add("readonly");
        }
        else if (Get(el, lib.PatternAvailability.IsRangeValuePatternAvailable, false))
        {
            value = Get(el, lib.RangeValue.Value, 0.0).ToString();
            range = Get(el, lib.RangeValue.Minimum, 0.0) + ".." + Get(el, lib.RangeValue.Maximum, 0.0);
        }
        nodes.Add(new JsonObject
        {
            ["key"] = key, ["parent"] = parent,
            // An editable document, such as Notepad's text, is a text box.
            ["role"] = ct == ControlType.Document && value != null && Get(el, lib.PatternAvailability.IsValuePatternAvailable, false) && !states.Any(n => (string)n == "readonly") ? "textbox" : Role(ct), ["name"] = Get(el, lib.Element.Name, ""),
            ["value"] = value, ["range"] = range, ["desc"] = Get(el, lib.Element.HelpText, ""),
            ["id"] = Get(el, lib.Element.AutomationId, ""), ["states"] = states,
            ["x"] = r.X - o.Left + r.Width / 2, ["y"] = r.Y - o.Top + r.Height / 2, ["w"] = r.Width, ["h"] = r.Height,
        });
        AutomationElement[] kids;
        try { kids = el.FindAllChildren(); } catch { return; }
        foreach (var k in kids) Walk(k, key, top, o, nodes, next);
    }

    // Role maps a UIA control type to the ARIA-style role that offstage's
    // snapshot filter knows.
    static string Role(ControlType t) => t switch
    {
        ControlType.Button or ControlType.SplitButton => "button",
        ControlType.Edit => "textbox",
        ControlType.Document => "document",
        ControlType.CheckBox => "checkbox",
        ControlType.RadioButton => "radio",
        ControlType.ComboBox => "combobox",
        ControlType.List => "listbox",
        ControlType.ListItem => "option",
        ControlType.Menu => "menu",
        ControlType.MenuBar => "menubar",
        ControlType.MenuItem => "menuitem",
        ControlType.Tab => "tablist",
        ControlType.TabItem => "tab",
        ControlType.Tree => "tree",
        ControlType.TreeItem => "treeitem",
        ControlType.Slider => "slider",
        ControlType.Spinner => "spinbutton",
        ControlType.Hyperlink => "link",
        ControlType.Text => "text",
        ControlType.Image => "img",
        ControlType.Window => "dialog",
        ControlType.ToolBar or ControlType.AppBar => "toolbar",
        ControlType.StatusBar => "status",
        ControlType.ProgressBar => "progressbar",
        ControlType.ScrollBar => "scrollbar",
        ControlType.DataGrid or ControlType.Table or ControlType.Calendar => "grid",
        ControlType.DataItem => "row",
        ControlType.Header => "rowgroup",
        ControlType.HeaderItem => "columnheader",
        ControlType.Separator => "separator",
        ControlType.ToolTip => "tooltip",
        ControlType.TitleBar => "banner",
        _ => "group",
    };

    static JsonNode Do(JsonObject req)
    {
        var key = (string)req["key"];
        if (!elements.TryGetValue(key, out var e)) throw new Exception("stale key " + key);
        var act = (string)req["act"];
        Action run = act switch
        {
            "click" => () => Click(e.el),
            "double_click" => () =>
            {
                if (e.el.Patterns.LegacyIAccessible.IsSupported) e.el.Patterns.LegacyIAccessible.Pattern.DoDefaultAction();
                else Click(e.el);
            },
            "type" => () => Type(e.el, (string)req["text"] ?? ""),
            "scroll" => () => Scroll(e.el, (string)req["direction"] ?? "down"),
            _ => throw new Unsupported($"{act} is not available on a windows-apps screen: use click, double_click, type or scroll"),
        };
        var old = GetWindowLongPtr(e.top, GWL_EXSTYLE);
        SetWindowLongPtr(e.top, GWL_EXSTYLE, (IntPtr)((long)old | WS_EX_NOACTIVATE));
        try
        {
            // A UIA call that opens a modal dialog can block until the dialog
            // closes, so the action runs on its own thread.
            var task = Task.Run(run);
            var done = task.Wait(TimeSpan.FromSeconds(5));
            Thread.Sleep(300); // a late activation still meets the style
            if (!done) return new JsonObject { ["note"] = "the action did not return within 5 s; the app may show a modal dialog" };
            return new JsonObject();
        }
        catch (AggregateException ae) when (ae.InnerException != null) { throw ae.InnerException; }
        finally { SetWindowLongPtr(e.top, GWL_EXSTYLE, old); }
    }

    static void Click(AutomationElement el)
    {
        var p = el.Patterns;
        if (p.Invoke.IsSupported) p.Invoke.Pattern.Invoke();
        else if (p.Toggle.IsSupported) p.Toggle.Pattern.Toggle();
        else if (p.SelectionItem.IsSupported) p.SelectionItem.Pattern.Select();
        else if (p.ExpandCollapse.IsSupported)
        {
            if (p.ExpandCollapse.Pattern.ExpandCollapseState.Value == ExpandCollapseState.Collapsed) p.ExpandCollapse.Pattern.Expand();
            else p.ExpandCollapse.Pattern.Collapse();
        }
        else if (p.LegacyIAccessible.IsSupported) p.LegacyIAccessible.Pattern.DoDefaultAction();
        else throw new Unsupported("the element has no invoke, toggle, select, expand or default action");
    }

    // Type appends text to the element's value, or posts it as characters
    // to the element's own window.
    static void Type(AutomationElement el, string text)
    {
        var p = el.Patterns;
        if (p.Value.IsSupported && !p.Value.Pattern.IsReadOnly.ValueOrDefault)
        {
            p.Value.Pattern.SetValue(p.Value.Pattern.Value.ValueOrDefault + text);
            return;
        }
        var h = el.Properties.NativeWindowHandle.ValueOrDefault;
        if (h == IntPtr.Zero) throw new Unsupported("the element takes no value and has no window of its own");
        foreach (var c in text.Replace("\r\n", "\r").Replace('\n', '\r')) PostMessage(h, WM_CHAR, (IntPtr)c, (IntPtr)1);
    }

    static void Scroll(AutomationElement el, string direction)
    {
        var walker = auto.TreeWalkerFactory.GetControlViewWalker();
        for (var cur = el; cur != null; cur = walker.GetParent(cur))
        {
            if (!cur.Patterns.Scroll.IsSupported) continue;
            var a = direction is "up" or "left" ? ScrollAmount.SmallDecrement : ScrollAmount.SmallIncrement;
            for (int i = 0; i < 3; i++)
            {
                if (direction is "left" or "right") cur.Patterns.Scroll.Pattern.Scroll(a, ScrollAmount.NoAmount);
                else cur.Patterns.Scroll.Pattern.Scroll(ScrollAmount.NoAmount, a);
            }
            return;
        }
        throw new Unsupported("neither the element nor its ancestors scroll");
    }

    static IDirect3DDevice Device()
    {
        if (device != null) return device;
        foreach (var type in new[] { 1, 5 }) // hardware, then WARP
        {
            if (D3D11CreateDevice(IntPtr.Zero, type, IntPtr.Zero, 0x20, IntPtr.Zero, 0, 7, out var dev, out _, out var ctx) != 0) continue;
            Marshal.Release(ctx);
            var iid = new Guid("54ec77fa-1377-44e6-8c32-88fd5f44c84c");
            Marshal.QueryInterface(dev, ref iid, out var dxgi);
            CreateDirect3D11DeviceFromDXGIDevice(dxgi, out var insp);
            Marshal.Release(dxgi); Marshal.Release(dev);
            device = MarshalInterface<IDirect3DDevice>.FromAbi(insp);
            Marshal.Release(insp);
            return device;
        }
        throw new Exception("no D3D11 device");
    }

    static JsonNode Shot(IntPtr hwnd, string path)
    {
        var dev = Device();
        var interop = ActivationFactory.Get("Windows.Graphics.Capture.GraphicsCaptureItem").AsInterface<IGraphicsCaptureItemInterop>();
        var itemIid = new Guid("79C3F95B-31F7-4EC2-A464-632EF5D30760");
        var p = interop.CreateForWindow(hwnd, ref itemIid);
        var item = GraphicsCaptureItem.FromAbi(p);
        Marshal.Release(p);
        using var pool = Direct3D11CaptureFramePool.CreateFreeThreaded(dev, DirectXPixelFormat.B8G8R8A8UIntNormalized, 1, item.Size);
        using var session = pool.CreateCaptureSession(item);
        session.IsCursorCaptureEnabled = false;
        try { session.IsBorderRequired = false; } catch { } // the yellow border needs no permission on Windows 11
        session.StartCapture();
        Direct3D11CaptureFrame frame = null;
        for (var t = DateTime.UtcNow; frame == null && DateTime.UtcNow - t < TimeSpan.FromSeconds(3);)
        {
            frame = pool.TryGetNextFrame();
            if (frame == null) Thread.Sleep(10);
        }
        if (frame == null) throw new Exception("no frame within 3 s");
        using (frame)
        {
            var sb = SoftwareBitmap.CreateCopyFromSurfaceAsync(frame.Surface, BitmapAlphaMode.Premultiplied).AsTask().GetAwaiter().GetResult();
            var ms = new InMemoryRandomAccessStream();
            var enc = BitmapEncoder.CreateAsync(BitmapEncoder.PngEncoderId, ms).AsTask().GetAwaiter().GetResult();
            enc.SetSoftwareBitmap(sb);
            enc.FlushAsync().AsTask().GetAwaiter().GetResult();
            ms.Seek(0);
            using var f = File.Create(path);
            ms.AsStreamForRead().CopyTo(f);
            return new JsonObject { ["width"] = sb.PixelWidth, ["height"] = sb.PixelHeight };
        }
    }
}
