# Show a WinForms or a WPF test window. A click on the button adds 1 to the
# count in the title, so the probe can tell a posted click from a UIA invoke.
param([string]$Kind)
if ($Kind -eq 'winforms') {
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
