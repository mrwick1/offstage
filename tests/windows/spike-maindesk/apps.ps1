# Show a WinForms or a WPF test window. A click on the button adds 1 to the
# count in the title, so the probe can tell a posted click from a UIA invoke.
param([string]$Kind)
if ($Kind -eq 'human') {
	# Stands in for the human's own window: it must keep the focus.
	Add-Type -AssemblyName System.Windows.Forms
	$f = New-Object Windows.Forms.Form
	$f.Text = 'human-window'; $f.StartPosition = 'Manual'; $f.Left = 200; $f.Top = 150; $f.Width = 700; $f.Height = 450
	$t = New-Object Windows.Forms.TextBox
	$t.Multiline = $true; $t.Dock = 'Fill'
	$f.Controls.Add($t)
	# This process makes its own input, so the foreground rights stay with it
	# and not with the spike that starts the agent's apps.
	Add-Type -Namespace H -Name In -MemberDefinition @'
[StructLayout(LayoutKind.Sequential)] public struct MI { public int type; public int pad; public int dx; public int dy; public uint data; public uint flags; public uint time; public System.IntPtr extra; }
[DllImport("user32.dll")] public static extern uint SendInput(uint n, MI[] i, int size);
[DllImport("user32.dll")] public static extern bool SetCursorPos(int x, int y);
public static void Send(uint flags) { var a = new MI[1]; a[0].flags = flags; SendInput(1, a, Marshal.SizeOf(typeof(MI))); }
'@
	$f.Add_Shown({
		[H.In]::SetCursorPos($f.Left + 350, $f.Top + 225) | Out-Null
		[H.In]::Send(2); [H.In]::Send(4)
	})
	$tm = New-Object Windows.Forms.Timer
	$tm.Interval = 1000
	$tm.Add_Tick({ [H.In]::Send(1) })
	$tm.Start()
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
