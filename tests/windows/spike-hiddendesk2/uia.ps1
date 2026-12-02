# Run UI Automation operations from a JSON file and write the results as JSON.
# It must run on the desktop that holds the windows.
param([string]$In, [string]$Out)
Add-Type -AssemblyName UIAutomationClient, UIAutomationTypes
$A = [System.Windows.Automation.AutomationElement]
$Scope = [System.Windows.Automation.TreeScope]
$root = $A::RootElement
$ops = Get-Content $In -Raw | ConvertFrom-Json
$res = @()
foreach ($op in $ops) {
	$r = [ordered]@{ op = $op.op; win = $op.win; name = $op.name; id = $op.id; type = $op.type }
	$t = [Diagnostics.Stopwatch]::StartNew()
	try {
		$tops = $root.FindAll($Scope::Children, [System.Windows.Automation.Condition]::TrueCondition)
		if ($op.op -eq 'tops') {
			$r.value = @($tops | ForEach-Object { $_.Current.ClassName + ' | ' + $_.Current.Name })
			$res += [pscustomobject]$r; continue
		}
		$top = $tops | Where-Object { $_.Current.Name -match $op.win } | Select-Object -First 1
		if (-not $top) { $r.err = 'no window'; $res += [pscustomobject]$r; continue }
		$r.top = $top.Current.Name
		$el = $top
		$c = $null
		if ($op.name) { $c = New-Object System.Windows.Automation.PropertyCondition($A::NameProperty, $op.name) }
		elseif ($op.id) { $c = New-Object System.Windows.Automation.PropertyCondition($A::AutomationIdProperty, $op.id) }
		elseif ($op.type) {
			$ct = [System.Windows.Automation.ControlType]::($op.type)
			$c = New-Object System.Windows.Automation.PropertyCondition($A::ControlTypeProperty, $ct)
		}
		if ($c) { $el = $top.FindFirst($Scope::Descendants, $c) }
		if (-not $el) { $r.err = 'no element'; $res += [pscustomobject]$r; continue }
		$b = $el.Current.BoundingRectangle
		$r.rect = @([int]$b.X, [int]$b.Y, [int]$b.Width, [int]$b.Height)
		$r.elname = $el.Current.Name
		switch ($op.op) {
			'invoke' { $el.GetCurrentPattern([System.Windows.Automation.InvokePattern]::Pattern).Invoke() }
			'set' { $el.GetCurrentPattern([System.Windows.Automation.ValuePattern]::Pattern).SetValue($op.value) }
			'read' {
				$v = $null
				try { $v = $el.GetCurrentPattern([System.Windows.Automation.ValuePattern]::Pattern).Current.Value } catch {}
				if ($null -eq $v) { try { $v = $el.GetCurrentPattern([System.Windows.Automation.TextPattern]::Pattern).DocumentRange.GetText(500) } catch {} }
				if ($null -eq $v) { $v = $el.Current.Name }
				$r.value = $v
			}
		}
	} catch { $r.err = "$_" }
	$r.ms = $t.ElapsedMilliseconds
	$res += [pscustomobject]$r
}
ConvertTo-Json -InputObject @($res) -Depth 4 | Set-Content -Encoding UTF8 $Out
