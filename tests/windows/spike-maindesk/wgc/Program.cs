// Capture windows by HWND with Windows.Graphics.Capture and write one PNG each.
// Usage: wgc <outdir> <hwnd-hex>...  Prints one JSON line per window.
using System.Diagnostics;
using System.Runtime.InteropServices;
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

static class Program
{
    [DllImport("d3d11.dll")]
    static extern int D3D11CreateDevice(IntPtr adapter, int driverType, IntPtr software, uint flags,
        IntPtr levels, uint n, uint sdk, out IntPtr device, out int level, out IntPtr ctx);

    [DllImport("d3d11.dll")]
    static extern int CreateDirect3D11DeviceFromDXGIDevice(IntPtr dxgi, out IntPtr inspectable);

    static string driver = "";

    static IDirect3DDevice Device()
    {
        foreach (var (type, name) in new[] { (1, "hardware"), (5, "warp") })
        {
            if (D3D11CreateDevice(IntPtr.Zero, type, IntPtr.Zero, 0x20, IntPtr.Zero, 0, 7, out var dev, out _, out var ctx) != 0) continue;
            Marshal.Release(ctx);
            var iid = new Guid("54ec77fa-1377-44e6-8c32-88fd5f44c84c");
            Marshal.QueryInterface(dev, ref iid, out var dxgi);
            CreateDirect3D11DeviceFromDXGIDevice(dxgi, out var insp);
            Marshal.Release(dxgi); Marshal.Release(dev);
            driver = name;
            var d = MarshalInterface<IDirect3DDevice>.FromAbi(insp);
            Marshal.Release(insp);
            return d;
        }
        throw new Exception("no D3D11 device");
    }

    static async Task<int> Main(string[] args)
    {
        var dev = Device();
        bool borderless = false;
        try { borderless = await GraphicsCaptureAccess.RequestAccessAsync(GraphicsCaptureAccessKind.Borderless) == Windows.Security.Authorization.AppCapabilityAccess.AppCapabilityAccessStatus.Allowed; } catch { }
        var factory = ActivationFactory.Get("Windows.Graphics.Capture.GraphicsCaptureItem");
        var interop = factory.AsInterface<IGraphicsCaptureItemInterop>();
        var itemIid = new Guid("79C3F95B-31F7-4EC2-A464-632EF5D30760");
        foreach (var a in args.Skip(1))
        {
            var t = Stopwatch.StartNew();
            string err = "";
            try
            {
                var hwnd = (IntPtr)Convert.ToInt64(a, 16);
                var p = interop.CreateForWindow(hwnd, ref itemIid);
                var item = GraphicsCaptureItem.FromAbi(p);
                Marshal.Release(p);
                using var pool = Direct3D11CaptureFramePool.CreateFreeThreaded(dev, DirectXPixelFormat.B8G8R8A8UIntNormalized, 1, item.Size);
                using var session = pool.CreateCaptureSession(item);
                session.IsCursorCaptureEnabled = false;
                if (borderless) try { session.IsBorderRequired = false; } catch (Exception e) { err += "border: " + e.Message + "; "; }
                session.StartCapture();
                Direct3D11CaptureFrame frame = null;
                while (frame == null && t.ElapsedMilliseconds < 3000) { frame = pool.TryGetNextFrame(); if (frame == null) await Task.Delay(10); }
                if (frame == null) throw new Exception("no frame in 3 s");
                using (frame)
                {
                    var sb = await SoftwareBitmap.CreateCopyFromSurfaceAsync(frame.Surface, BitmapAlphaMode.Premultiplied);
                    var ms = new InMemoryRandomAccessStream();
                    var enc = await BitmapEncoder.CreateAsync(BitmapEncoder.PngEncoderId, ms);
                    enc.SetSoftwareBitmap(sb);
                    await enc.FlushAsync();
                    ms.Seek(0);
                    using var f = File.Create(Path.Combine(args[0], $"wgc-{a}.png"));
                    await ms.AsStreamForRead().CopyToAsync(f);
                }
            }
            catch (Exception e) { err += e.GetType().Name + ": " + e.Message; }
            Console.WriteLine(System.Text.Json.JsonSerializer.Serialize(new { hwnd = a, ms = t.ElapsedMilliseconds, driver, borderless, err }));
        }
        return 0;
    }
}
