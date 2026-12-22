# Driven only by TestPackagedWindowsRoundTrip on a dedicated interactive desktop.
# Windows PowerShell supplies the .NET Framework UI Automation client.
param([int]$TestProcess, [string]$Folder, [string]$Bucket)

$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName UIAutomationClient,UIAutomationTypes,WindowsBase
$ui = [System.Windows.Automation.AutomationElement]
$scope = [System.Windows.Automation.TreeScope]::Descendants
$all = [System.Windows.Automation.Condition]::TrueCondition
$app = Get-Process -Id $TestProcess
if ($app.Path -ine $env:HARBOR_ACCEPTANCE_EXE -or !(Test-Path -LiteralPath "$Folder\Picked\Picked 96.bin")) {
    throw 'Not the isolated desktop fixture'
}

function Wait-Harbor([string]$step, [scriptblock]$condition, [int]$seconds=30) {
    $deadline = [DateTime]::UtcNow.AddSeconds($seconds)
    do {
        $app.Refresh()
        if ($app.HasExited) { throw "Harbor exited during $step" }
        if (!$app.Responding) { throw "Harbor stopped responding during $step" }
        try {
            $value = & $condition
            if ($value) { return $value }
        } catch [System.Windows.Automation.ElementNotAvailableException] {}
        Start-Sleep -Milliseconds 300
    } while ([DateTime]::UtcNow -lt $deadline)
    throw "Timed out during $step"
}

function Find-TestControl([string]$id) {
    $c = New-Object System.Windows.Automation.PropertyCondition($ui::AutomationIdProperty,$id)
    $win.FindFirst($scope,$c)
}

function Find-TestName([string]$name) {
    foreach ($el in $win.FindAll($scope,$all)) {
        if ($el.Current.ControlType.ProgrammaticName -eq 'ControlType.Button' -and $el.Current.Name -like $name) {
            return $el
        }
    }
}

function Invoke-HarborButton($el) {
    if (!$el -or !$el.Current.IsEnabled) { throw 'Disabled or missing control' }
    foreach ($kind in 'Invoke','Toggle','ExpandCollapse') {
        $pattern = $el.GetSupportedPatterns() | Where-Object ProgrammaticName -eq "$($kind)PatternIdentifiers.Pattern"
        if ($pattern) {
            $action = $el.GetCurrentPattern($pattern)
            if ($kind -eq 'Invoke') { $action.Invoke() }
            if ($kind -eq 'Toggle') { $action.Toggle() }
            if ($kind -eq 'ExpandCollapse') { $action.Expand() }
            return
        }
    }
    throw "Cannot activate $($el.Current.AutomationId)"
}

function Open-HarborCommand([string]$caption, [string]$command) {
    Invoke-HarborButton (Find-TestName $caption)
    Invoke-HarborButton (Wait-Harbor $command { Find-TestControl $command })
}

function Get-FixtureDialog {
    $c = New-Object System.Windows.Automation.PropertyCondition($ui::ProcessIdProperty,[int]$app.Id)
    foreach ($parent in @($ui::RootElement,$win)) {
        foreach ($el in $parent.FindAll([System.Windows.Automation.TreeScope]::Children,$c)) {
            if ($el.Current.ClassName -eq '#32770') { return $el }
        }
    }
}

Add-Type -TypeDefinition @"
using System;
using System.Runtime.InteropServices;
public static class FixtureWindow {
 [DllImport("user32.dll",CharSet=CharSet.Unicode)] public static extern IntPtr SendMessageTimeout(IntPtr w, uint m, IntPtr key, string value, uint flags, uint ms, out IntPtr result);
 [DllImport("user32.dll")] public static extern bool PostMessage(IntPtr w, uint m, IntPtr key, IntPtr v);
 [DllImport("user32.dll")] public static extern uint GetWindowThreadProcessId(IntPtr w, out int pid);
}
"@
function Set-TestDialog([string]$value){
 $dialog=Wait-Harbor 'native picker' { Get-FixtureDialog }
 Start-Sleep -Milliseconds 600
 $items=$dialog.FindAll($scope,$all)
 $field=$items | Where-Object { $_.Current.ClassName -eq 'Edit' -and $_.Current.AutomationId -in '1148','1152' }|Select-Object -First 1
 $button=$items | Where-Object { $_.Current.ClassName -eq 'Button' -and $_.Current.AutomationId -eq '1' }|Select-Object -First 1
 if(!$field -or !$button){throw 'Cannot identify picker controls'}
 $edit=[intptr]$field.Current.NativeWindowHandle
 $ok=[intptr]$button.Current.NativeWindowHandle
 foreach ($w in @($edit,$ok)) {
   $owner=0
   [void][FixtureWindow]::GetWindowThreadProcessId($w,[ref]$owner)
   if ($owner -ne $app.Id) {throw 'Not the test picker'}
 }
 $result=[intptr]::Zero
 if (![FixtureWindow]::SendMessageTimeout($edit,12,[intptr]::Zero,$value,2,3000,[ref]$result) -or !$result){throw 'Could not enter fixture path'}
 Start-Sleep -Milliseconds 250
 if (![FixtureWindow]::PostMessage($ok,245,[intptr]::Zero,[intptr]::Zero)){throw 'Could not accept selection'}
 [void](Wait-Harbor 'close picker' { !(Get-FixtureDialog) })
}

Add-Type -ReferencedAssemblies System.Drawing -TypeDefinition @"
using System;
using System.Runtime.InteropServices;
public static class FixtureDrag {
 [DllImport("user32.dll")] public static extern IntPtr SetThreadDpiAwarenessContext(IntPtr v);
 [DllImport("user32.dll")] public static extern int GetSystemMetrics(int i);
 [DllImport("user32.dll")] public static extern bool SetWindowPos(IntPtr w, IntPtr after, int x,int y,int cx,int cy,uint flags);
 [DllImport("user32.dll")] public static extern bool ShowWindow(IntPtr w,int how);
 [DllImport("user32.dll")] public static extern bool SetCursorPos(int x,int y);
 [DllImport("user32.dll")] public static extern IntPtr WindowFromPoint(System.Drawing.Point point);
 [DllImport("user32.dll")] public static extern IntPtr GetAncestor(IntPtr child,int flag);
 [DllImport("user32.dll")] public static extern bool GetCursorPos(out System.Drawing.Point pt);
 [DllImport("user32.dll")] public static extern void keybd_event(byte key,byte scan,uint flags,UIntPtr extra);
 public static bool At(int x,int y,IntPtr expected) {
    System.Drawing.Point p;
    return GetCursorPos(out p) && p.X==x && p.Y==y && Hit(x,y,expected);
 }
 [DllImport("user32.dll")] public static extern void mouse_event(uint flags,uint x,uint y,uint data,UIntPtr extra);
 public static bool Hit(int x,int y,IntPtr expected) {
    return GetAncestor(WindowFromPoint(new System.Drawing.Point(x,y)),2)==expected;
 }
}
"@
function Invoke-FixtureDrag($view){
 $sourceWin=[IntPtr]$view.HWND
 $targetWin=$app.MainWindowHandle
 if($view.Document.Folder.Self.Path -ine $source -or $view.Document.Folder.Items().Count -ne 2){throw 'Unexpected source folder'}
 $prev=[FixtureDrag]::SetThreadDpiAwarenessContext([intptr](-4))
 try {
  $w=[FixtureDrag]::GetSystemMetrics(0)
  $h=[FixtureDrag]::GetSystemMetrics(1)
  Write-Host "Positioning fixture windows on ${w}x${h} desktop"
  [void][FixtureDrag]::ShowWindow($targetWin,9)
  [void][FixtureDrag]::SetWindowPos($targetWin,[intptr]::Zero,[math]::Max(0,$w-1900),0,[math]::Min(1900,$w),[math]::Min(1220,$h-48),64)
  [void][FixtureDrag]::ShowWindow($sourceWin,9)
  [void][FixtureDrag]::SetWindowPos($sourceWin,[intptr](-1),0,0,[math]::Min(1050,[int]($w*0.57)),[math]::Min(900,$h-48),64)
  Start-Sleep -Milliseconds 800
  $items=$view.Document.Folder.Items()
  $view.Document.SelectItem($items.Item(0),29)
  $view.Document.SelectItem($items.Item(1),1)
  Start-Sleep -Milliseconds 300
  $exp=$ui::FromHandle($sourceWin)
  $node=$exp.FindAll($scope,$all)|Where-Object { $_.Current.ControlType.ProgrammaticName -eq 'ControlType.ListItem' -and $_.Current.Name -eq 'Dropped' }|Select-Object -First 1
  if (!$node) { throw 'Cannot find the selected Dropped folder in the fixture Explorer view' }
  $from=$node.Current.BoundingRectangle
  $target=Find-TestControl 'file-list'
  if (!$target) { throw 'Cannot identify the Harbor file pane' }
  $area=$target.Current.BoundingRectangle
  if ($from.IsEmpty -or $area.IsEmpty) { throw 'Missing fixture or file pane bounds' }
  $sx=[int]$from.Left+[math]::Min(30,[int]($from.Width/2))
  $sy=[int]($from.Top+$from.Height/2)
  $tx=[int]([math]::Min($area.Right,$w)-62)
  $ty=[int]($area.Top+$area.Height*0.65)
  if (!$area.Contains($tx,$ty) -or !$from.Contains($sx,$sy)) { throw 'Point outside fixture bounds' }
  Write-Host "Fixture Explorer item $from, Harbor list $area"
  Write-Host "Drag endpoints $sx,$sy verified $([FixtureDrag]::Hit($sx,$sy,$sourceWin)) to $tx,$ty verified $([FixtureDrag]::Hit($tx,$ty,$targetWin))"
  [void](Wait-Harbor 'drag endpoints' { [FixtureDrag]::Hit($sx,$sy,$sourceWin) -and [FixtureDrag]::Hit($tx,$ty,$targetWin) })
  if ($view.Document.SelectedItems().Count -ne 2 -or $view.Document.Folder.Self.Path -ine $source -or !$node -or $ty -lt 150 -or
    ![FixtureDrag]::Hit($sx,$sy,$sourceWin) -or ![FixtureDrag]::Hit($tx,$ty,$targetWin)){throw "Test windows unavailable $sx $sy to $tx $ty"}
  if(![FixtureDrag]::SetCursorPos($sx,$sy)){throw 'Interactive desktop unavailable'}
  Start-Sleep -Milliseconds 150
  if ($view.Document.Folder.Self.Path -ine $source -or ![FixtureDrag]::At($sx,$sy,$sourceWin)){throw 'Lost Explorer source'}
  [FixtureDrag]::mouse_event(2,0,0,0,[uintptr]::Zero)
  try{
    Start-Sleep -Milliseconds 150
    for ($i=1;$i -le 48;$i++) {
      [void][FixtureDrag]::SetCursorPos([int]($sx+($tx-$sx)*$i/48),[int]($sy+($ty-$sy)*$i/48))
      Start-Sleep -Milliseconds 20
    }
    Start-Sleep -Milliseconds 600
  } finally {
    $safe = !$app.HasExited -and [FixtureDrag]::At($tx,$ty,$targetWin)
    if (!$safe) {
      [FixtureDrag]::keybd_event(27,0,0,[uintptr]::Zero)
      [FixtureDrag]::keybd_event(27,0,2,[uintptr]::Zero)
      Start-Sleep -Milliseconds 200
    }
    [FixtureDrag]::mouse_event(4,0,0,0,[uintptr]::Zero)
  }
  if (!$safe) { throw 'Lost Harbor drop target' }
 } finally { [void][FixtureDrag]::SetWindowPos($sourceWin,[intptr](-2),0,0,0,0,19)
  [void][FixtureDrag]::SetThreadDpiAwarenessContext($prev) }
}

function Wait-CompletedTasks([int]$count,[switch]$Final) {
    # Dialog closure may precede the first poll showing the new tasks.
    [void](Wait-Harbor 'idle task filters' {
        if (Find-TestName 'Failed ([1-9]*)') { throw 'A task failed' }
        Find-TestName 'All (0)'
    } 150)
    Open-HarborCommand 'View' 'task-history'
    $completed = New-Object System.Windows.Automation.PropertyCondition($ui::NameProperty,'Completed')
    [void](Wait-Harbor "$count completed tasks in history" {
        if (Find-TestName 'Failed ([1-9]*)') { throw 'A task failed' }
        if (!(Find-TestControl 'task-history-label') -and (Find-TestName 'All (0)') -and
            $win.FindAll($scope,$completed).Count -ne $count) {
            Open-HarborCommand 'View' 'task-history'
        }
        $win.FindAll($scope,$completed).Count -eq $count -and (Find-TestName 'All (0)')
    } 150)
    Write-Host "Verified $count completed tasks"
    if (!$Final) { Invoke-HarborButton (Find-TestName 'All (0)') }
}

function Confirm-Review([string]$group,[int]$entries,[int]$total) {
    [void](Wait-Harbor "$group upload review" {
        (Find-TestName "Remove $group/Nested/large.bin") -and (Find-TestName "Remove $group 96.bin") -and
        (Find-TestName "Remove $group/Empty")
    })
    $buttons = @((Find-TestControl 'upload-dialog').FindAll($scope,$all) | Where-Object {
        $_.Current.ControlType.ProgrammaticName -eq 'ControlType.Button' -and
        $_.Current.Name -like 'Remove *' -and $_.Current.Name -ne 'Remove all'
    })
    if ($buttons.Count -ne $entries) { throw "Unexpected $group draft count $($buttons.Count)" }
    $labels = (Find-TestControl 'upload-dialog').FindAll($scope,$all) | ForEach-Object { $_.Current.Name }
    if (!($labels -like 'Harbor ZIP fixture*') -or $labels -notcontains "s3://$Bucket/" -or
        !($labels -like 'Files with the same object key will be replaced.*')) {
        throw 'Incorrect upload connection, destination or overwrite warning'
    }
    Invoke-HarborButton (Find-TestControl 'upload-confirm')
    [void](Wait-Harbor 'queue files' { !(Find-TestControl 'upload-dialog') } 120)
    Wait-CompletedTasks $total
    Write-Host "Reviewed and completed $group batch"
}

$handle = Wait-Harbor 'window' { $app.Refresh(); $app.MainWindowHandle.ToInt64() }
$win = $ui::FromHandle([intptr]$handle)
Invoke-HarborButton (Wait-Harbor 'fixture account' { Find-TestName 'Harbor ZIP fixture*' })
Invoke-HarborButton (Wait-Harbor 'fixture bucket' { Find-TestName $Bucket })
[void](Wait-Harbor 'connected' { (Find-TestControl 'upload').Current.IsEnabled })
Open-HarborCommand 'Files' 'upload-files'
Set-TestDialog ('"'+$Folder+'\Picked\Picked 96.bin" "'+$Folder+'\Picked\Second.txt"')
[void](Wait-Harbor 'multiple files' { Find-TestName 'Remove Second.txt' })
Invoke-HarborButton (Find-TestControl 'upload-add-folder')
Set-TestDialog "$Folder\Picked\Picked"
Confirm-Review 'Picked' 5 4

$shell = New-Object -ComObject Shell.Application
function Close-FixtureView($current, [string]$path) {
    $handle = $current.HWND
    $views = @($shell.Windows() | Where-Object { $_.HWND -eq $handle })
    if ($prior -notcontains $handle -and $views.Count -eq 1 -and $current.Document.Folder.Self.Path -ieq $path) {
        $current.Quit()
    }
}
$prior = @($shell.Windows() | ForEach-Object { $_.HWND })
if ($env:HARBOR_ACCEPTANCE_DRIVER -eq "pickers") {
    Write-Host "Picker-only run. The separate Explorer drag remains untested."
    $expectedTasks = 8
} else {
    $expectedTasks = 14
    $source = Join-Path $Folder 'Dropped'
    Write-Host 'Opening synthetic Dropped folder in Explorer'
    $shell.Explore($source)
    $view = Wait-Harbor 'fixture Explorer window' {
        foreach ($candidate in @($shell.Windows())) {
            if ($candidate.Document.Folder.Self.Path -ieq $source -and $prior -notcontains $candidate.HWND) {
                return $candidate
            }
        }
    }
    try {
        Invoke-FixtureDrag $view
        Confirm-Review 'Dropped' 4 7
    } finally {
        Close-FixtureView $view $source
    }
}
Open-HarborCommand 'Buckets' 'download-bucket'
Set-TestDialog "$Folder\Save"
$field = Wait-Harbor 'save review' { Find-TestControl 'save-path' }
$chosen = $field.GetCurrentPattern([System.Windows.Automation.ValuePattern]::Pattern).Current.Value
if ($chosen -ine "$Folder\Save") { throw 'Unexpected download location' }
Invoke-HarborButton (Find-TestControl 'save-confirm')
[void](Wait-Harbor 'downloads submitted' { !(Find-TestControl 'save-dialog') } 60)
Wait-CompletedTasks $expectedTasks -Final
$show = Wait-Harbor 'saved Unicode item' { Find-TestName 'Show in Explorer*Picked*Nested*#2.txt' }
Invoke-HarborButton $show
$expected = Get-ChildItem -LiteralPath "$Folder\Save\Picked\Nested" -Filter '*.txt'
$selected = Wait-Harbor 'Explorer selection' {
    foreach ($candidate in @($shell.Windows())) {
        if ($candidate.Document.Folder.Self.Path -ieq $expected.DirectoryName -and
            $candidate.Document.SelectedItems().Count -eq 1 -and
            $candidate.Document.SelectedItems().Item(0).Path -ieq $expected.FullName) { return $candidate }
    }
}
Close-FixtureView $selected $expected.DirectoryName
Write-Host 'Confirmed exact Unicode selection in Explorer'
if (!$app.CloseMainWindow()) { throw 'Could not close test window' }
