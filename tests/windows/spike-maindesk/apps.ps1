# Show a WinForms or a WPF test window. A click on the button adds 1 to the
# count in the title, so the probe can tell a posted click from a UIA invoke.
param([string]$Kind)
if ($Kind -eq 'human') {
	# Stands in for the human: it types a key every 150 ms and clicks itself
	# every second, from its own process, so the foreground rights stay with it.
	# It stays on top, so its clicks always land on it and take the focus back.
	# It counts the keys that reach it. The file C:\spike-m\idle stops all input.
	Add-Type -AssemblyName System.Windows.Forms
	$f = New-Object Windows.Forms.Form
	$f.Text = 'human-window'; $f.TopMost = $true; $f.StartPosition = 'Manual'; $f.Left = 200; $f.Top = 150; $f.Width = 700; $f.Height = 450
	$t = New-Object Windows.Forms.TextBox
	$t.Multiline = $true; $t.Dock = 'Fill'
	$f.Controls.Add($t)
	Add-Type -Namespace H -Name In -MemberDefinition @'
[StructLayout(LayoutKind.Sequential)] public struct MI { public int type; public int pad; public int dx; public int dy; public uint data; public uint flags; public uint time; public System.IntPtr extra; }
[StructLayout(LayoutKind.Sequential, Size = 40)] public struct KI { public int type; public int pad; public ushort vk; public ushort scan; public uint flags; public uint time; }
[DllImport("user32.dll")] public static extern uint SendInput(uint n, MI[] i, int size);
[DllImport("user32.dll", EntryPoint = "SendInput")] public static extern uint SendKeys(uint n, KI[] i, int size);
[DllImport("user32.dll")] public static extern bool SetCursorPos(int x, int y);
[DllImport("user32.dll")] public static extern bool GetCursorPos(out long p);
[DllImport("user32.dll")] public static extern System.IntPtr WindowFromPoint(long p);
[DllImport("user32.dll")] public static extern System.IntPtr GetAncestor(System.IntPtr h, uint f);
public static bool Over(System.IntPtr me) { long p; GetCursorPos(out p); return GetAncestor(WindowFromPoint(p), 2) == me; }
public static uint Mouse(uint flags) { var a = new MI[1]; a[0].flags = flags; return SendInput(1, a, Marshal.SizeOf(typeof(MI))); }
public static uint Key(ushort vk) { var a = new KI[2]; a[0].type = 1; a[0].vk = vk; a[1].type = 1; a[1].vk = vk; a[1].flags = 2; return SendKeys(2, a, 40); }
'@
	$script:sent = 0; $script:failed = 0; $script:clicks = 0; $script:skipped = 0
	$f.Add_Shown({
		[H.In]::SetCursorPos($f.Left + 350, $f.Top + 225) | Out-Null
		[H.In]::Mouse(2) | Out-Null; [H.In]::Mouse(4) | Out-Null
	})
	$keys = New-Object Windows.Forms.Timer
	$keys.Interval = 150
	$keys.Add_Tick({
		if (Test-Path 'C:\spike-m\idle') { return }
		if ([H.In]::Key(0x58) -eq 2) { $script:sent++ } else { $script:failed++ }
	})
	$click = New-Object Windows.Forms.Timer
	$click.Interval = 1000
	$click.Add_Tick({
		$idle = Test-Path 'C:\spike-m\idle'
		# A human clicks only on their own window, never on an agent window.
		if (-not $idle) {
			if ([H.In]::Over($f.Handle)) { [H.In]::Mouse(2) | Out-Null; [H.In]::Mouse(4) | Out-Null; $script:clicks++ } else { $script:skipped++ }
		}
		@{ sent = $script:sent; failed = $script:failed; received = $t.Text.Length; clicks = $script:clicks; skipped = $script:skipped; idle = $idle } |
			ConvertTo-Json -Compress | Set-Content 'C:\spike-m\human.json'
	})
	$keys.Start(); $click.Start()
	[Windows.Forms.Application]::Run($f)
} elseif ($Kind -eq 'winforms') {
	Add-Type -AssemblyName System.Windows.Forms
	$f = New-Object Windows.Forms.Form
	$f.Text = 'wf-0'; $f.StartPosition = 'Manual'; $f.Left = 40; $f.Top = 40; $f.Width = 500; $f.Height = 300
	$b = New-Object Windows.Forms.Button
	$b.Text = 'Press'; $b.Left = 20; $b.Top = 20; $b.Width = 150; $b.Height = 50
	$script:n = 0
	$b.Add_Click({ $script:n++; $f.Text = "wf-$script:n" })
	$t = New-Object Windows.Forms.TextBox
	$t.Left = 20; $t.Top = 100; $t.Width = 300; $t.AccessibleName = 'wfbox'
	$f.Controls.Add($b); $f.Controls.Add($t)
	[Windows.Forms.Application]::Run($f)
} else {
	Add-Type -AssemblyName PresentationFramework
	$w = New-Object Windows.Window
	$w.Title = 'wpf-0'; $w.WindowStartupLocation = 'Manual'; $w.Left = 600; $w.Top = 40; $w.Width = 500; $w.Height = 300
	$sp = New-Object Windows.Controls.StackPanel
	$b = New-Object Windows.Controls.Button
	$b.Content = 'Tap'; $b.Width = 150; $b.Height = 50
	$script:n = 0
	$b.Add_Click({ $script:n++; $w.Title = "wpf-$script:n" })
	$t = New-Object Windows.Controls.TextBox
	$t.Width = 300; $t.Height = 30
	[System.Windows.Automation.AutomationProperties]::SetName($t, 'wpfbox')
	$sp.Children.Add($b) | Out-Null; $sp.Children.Add($t) | Out-Null
	$w.Content = $sp
	$w.ShowDialog() | Out-Null
}
