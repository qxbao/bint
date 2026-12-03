# Trình cài Bint cho Windows: tải binary dựng sẵn từ GitHub Release, kiểm SHA-256, cài vào một thư mục và thêm
# thư mục đó vào PATH của người dùng. Chạy được trong Windows PowerShell 5.1 và PowerShell 7:
#
#   irm https://raw.githubusercontent.com/qxbao/bint/main/install.ps1 | iex
#
# Linux và macOS dùng install.sh (xem docs/ci-cd.md, mục "CD (release.yml)").
#
# Biến môi trường (tất cả tuỳ chọn; đặt trước lệnh trên, vd  $env:BINT_VERSION = '1.0.0'):
#   BINT_VERSION         phiên bản cần cài, có hoặc không có "v" đứng đầu (vd 1.0.0 hoặc v1.0.0).
#                        Mặc định: bản release mới nhất (không tính bản thử -rc).
#   BINT_INSTALL_DIR     thư mục đích. Mặc định: $env:LOCALAPPDATA\Programs\bint
#   BINT_DOWNLOAD_BASE   gốc URL tải tài sản, đường dẫn đầy đủ là <gốc>/v<ver>/<tệp>.
#                        Mặc định: https://github.com/qxbao/bint/releases/download (đổi để dùng bản sao/kiểm thử).
#   BINT_NO_MODIFY_PATH=1  không sửa PATH (cả PATH người dùng lẫn phiên hiện tại).
#   BINT_KEEP_SOURCE_BUILD=1  giữ lại bint.exe dựng từ mã nguồn trong thư mục bin của Go (GOBIN, GOPATH\bin).
#                        Mặc định, sau khi cài các bản đó bị xoá để không che bản chính thức.
#   BINT_NO_VERIFY=1     bỏ qua kiểm SHA-256 (không khuyến nghị).
#   BINT_ARCH            ép kiến trúc (amd64|arm64) thay cho tự dò; dùng khi kiểm thử.
#   BINT_LATEST_URL      URL trả JSON có "tag_name" của bản mới nhất. Mặc định:
#                        https://api.github.com/repos/qxbao/bint/releases/latest
#   BINT_ENV_SUBKEY      khoá con của HKCU chứa PATH người dùng (mặc định Environment); chỉ để kiểm thử.
#
# Không dùng khối param() (đường ống `| iex` không truyền được tham số), không gọi `exit` (sẽ đóng shell của người
# dùng) và đặt toàn bộ mã trong một scriptblock để không để lại hàm hay biến trong phiên. Lỗi báo bằng throw.
# Thông báo chỉ dùng ASCII: PowerShell 5.1 và console cũ làm hỏng tiếng Việt có dấu.

& {
    $ErrorActionPreference = 'Stop'
    # Windows PowerShell 5.1 vẽ thanh tiến trình rất chậm khi tải tệp; thay đổi này chỉ có hiệu lực trong scriptblock.
    $ProgressPreference = 'SilentlyContinue'

    $repo = 'qxbao/bint'

    # Windows PowerShell 5.1 mặc định chỉ bật TLS 1.0/1.1; GitHub đòi TLS 1.2.
    try {
        [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
    } catch {
        # Môi trường không có ServicePointManager (hiếm): bỏ qua, PowerShell 7 tự dùng TLS hiện đại.
    }

    # --- Kiến trúc ---
    $arch = $env:BINT_ARCH
    if (-not $arch) {
        # PowerShell 32-bit trên Windows 64-bit báo x86 ở PROCESSOR_ARCHITECTURE; kiến trúc thật nằm ở PROCESSOR_ARCHITEW6432.
        $raw = $env:PROCESSOR_ARCHITEW6432
        if (-not $raw) { $raw = $env:PROCESSOR_ARCHITECTURE }
        switch ($raw) {
            'AMD64' { $arch = 'amd64' }
            'ARM64' { $arch = 'arm64' }
            default { throw "bint-install: unsupported architecture '$raw' (supported: AMD64, ARM64)" }
        }
    }
    if ($arch -ne 'amd64' -and $arch -ne 'arm64') {
        throw "bint-install: unsupported architecture '$arch' (supported: amd64, arm64)"
    }

    # --- Phiên bản ---
    $version = $env:BINT_VERSION
    if ($version) {
        $version = $version.Trim()
        if ($version.StartsWith('v')) { $version = $version.Substring(1) }
    } else {
        $latestUrl = $env:BINT_LATEST_URL
        if (-not $latestUrl) { $latestUrl = "https://api.github.com/repos/$repo/releases/latest" }
        Write-Host 'bint-install: looking up the latest release'
        try {
            $release = Invoke-RestMethod -UseBasicParsing -Uri $latestUrl
        } catch {
            throw "bint-install: cannot query the latest release ($latestUrl): $($_.Exception.Message) Set `$env:BINT_VERSION (e.g. '1.0.0') to skip this lookup"
        }
        $version = [string]$release.tag_name
        if (-not $version) { throw "bint-install: no published release found at $latestUrl. Set `$env:BINT_VERSION to install a specific version" }
        if ($version.StartsWith('v')) { $version = $version.Substring(1) }
    }
    if ($version -notmatch '^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$') {
        throw "bint-install: invalid version '$version' (expected X.Y.Z or X.Y.Z-rc.N)"
    }

    $base = $env:BINT_DOWNLOAD_BASE
    if (-not $base) { $base = "https://github.com/$repo/releases/download" }
    $base = $base.TrimEnd('/')
    $name = "bint_${version}_windows_${arch}"
    $asset = "$name.zip"

    $dir = $env:BINT_INSTALL_DIR
    if (-not $dir) {
        if (-not $env:LOCALAPPDATA) { throw 'bint-install: LOCALAPPDATA is not set; set $env:BINT_INSTALL_DIR' }
        $dir = Join-Path $env:LOCALAPPDATA 'Programs\bint'
    }

    $tmp = Join-Path ([IO.Path]::GetTempPath()) ('bint-install-' + [Guid]::NewGuid().ToString('N'))
    New-Item -ItemType Directory -Path $tmp | Out-Null
    try {
        Write-Host "bint-install: installing bint v$version (windows/$arch) to $dir"
        $zip = Join-Path $tmp $asset
        $url = "$base/v$version/$asset"
        try {
            Invoke-WebRequest -UseBasicParsing -Uri $url -OutFile $zip
        } catch {
            throw "bint-install: download failed: $url ($($_.Exception.Message)). Does release v$version exist for windows/$arch?"
        }

        # --- Kiểm SHA-256 ---
        if ($env:BINT_NO_VERIFY -eq '1') {
            Write-Warning 'bint-install: BINT_NO_VERIFY=1: skipping SHA-256 verification'
        } else {
            $sumsUrl = "$base/v$version/SHA256SUMS"
            $sums = Join-Path $tmp 'SHA256SUMS'
            try {
                Invoke-WebRequest -UseBasicParsing -Uri $sumsUrl -OutFile $sums
            } catch {
                throw "bint-install: download failed: $sumsUrl ($($_.Exception.Message))"
            }
            $want = $null
            foreach ($line in (Get-Content -LiteralPath $sums)) {
                # Dạng sha256sum: "<băm>  <tên>" hoặc "<băm> *<tên>".
                if ($line -match '^([0-9A-Fa-f]{64})\s+\*?(.+?)\s*$' -and $Matches[2] -eq $asset) {
                    $want = $Matches[1]
                    break
                }
            }
            if (-not $want) { throw "bint-install: $asset is not listed in SHA256SUMS" }
            $got = (Get-FileHash -Algorithm SHA256 -LiteralPath $zip).Hash
            if ($got -ne $want) {
                throw "bint-install: SHA-256 mismatch for $asset (expected $($want.ToLower()), got $($got.ToLower())). Nothing was installed"
            }
            Write-Host 'bint-install: SHA-256 verified'
        }

        # --- Giải nén ---
        $extract = Join-Path $tmp 'x'
        Expand-Archive -LiteralPath $zip -DestinationPath $extract -Force
        $src = Join-Path $extract "$name\bint.exe"
        if (-not (Test-Path -LiteralPath $src -PathType Leaf)) { throw "bint-install: archive does not contain $name\bint.exe" }

        # --- Cài ---
        New-Item -ItemType Directory -Path $dir -Force | Out-Null
        $dest = Join-Path $dir 'bint.exe'
        $old = "$dest.old"
        $moved = $false
        if (Test-Path -LiteralPath $dest) {
            # Windows không cho ghi đè exe đang chạy nhưng cho đổi tên nó: dời bản cũ sang .old rồi chép bản mới vào.
            if (Test-Path -LiteralPath $old) { Remove-Item -LiteralPath $old -Force -ErrorAction SilentlyContinue }
            try {
                Move-Item -LiteralPath $dest -Destination $old -Force
                $moved = $true
            } catch {
                throw "bint-install: cannot replace $dest ($($_.Exception.Message)). Close programs using it and retry"
            }
        }
        try {
            Copy-Item -LiteralPath $src -Destination $dest -Force
        } catch {
            if ($moved) { Move-Item -LiteralPath $old -Destination $dest -Force -ErrorAction SilentlyContinue }
            throw "bint-install: cannot write $dest ($($_.Exception.Message))"
        }
        if ($moved) { Remove-Item -LiteralPath $old -Force -ErrorAction SilentlyContinue }
        Write-Host "bint-install: installed $dest"

        # --- Các bản bint khác ---
        $norm = { param($p) $p.Trim().TrimEnd('\') }
        # Mục PATH -> đường dẫn thư mục đã bung %VAR%; rỗng nếu không phải đường dẫn tuyệt đối.
        $expand = {
            param($p)
            $x = [Environment]::ExpandEnvironmentVariables($p.Trim().Trim('"')).Replace('/', '\').TrimEnd('\')
            if ($x -match '^([A-Za-z]:|\\\\)') { $x } else { '' }
        }
        $wantPath = & $norm $dir
        $fullDir = (Get-Item -LiteralPath $dir -Force).FullName.TrimEnd('\')
        $destFull = "$fullDir\bint.exe"

        # Thư mục mà `go install` đặt tệp vào.
        $goDirs = @()
        $gobin = $env:GOBIN
        $gopath = $env:GOPATH
        if (Get-Command go -CommandType Application -ErrorAction SilentlyContinue) {
            if (-not $gobin) { try { $gobin = [string](& go env GOBIN) } catch { } }
            if (-not $gopath) { try { $gopath = [string](& go env GOPATH) } catch { } }
        }
        if ($gopath) { $gopath = ($gopath -split ';')[0] }
        if (-not $gopath -and $env:USERPROFILE) { $gopath = "$($env:USERPROFILE.TrimEnd('\'))\go" }
        if ($gobin) { $goDirs += & $expand $gobin }
        if ($gopath) { $goDirs += & $expand "$($gopath.TrimEnd('\'))\bin" }
        $goDirs = @($goDirs | Where-Object { $_ } | Select-Object -Unique)

        # So thư mục bằng tệp đánh dấu: đúng cả khi đường dẫn khác chữ (junction, tên 8.3) trỏ cùng một chỗ,
        # để không bao giờ xoá nhầm bản vừa cài.
        $probe = '.bint-probe-' + [Guid]::NewGuid().ToString('N')
        [IO.File]::WriteAllText("$fullDir\$probe", '')
        try {
            $isInstallDir = { param($d) [IO.File]::Exists("$d\$probe") }
            $hasOtherBint = {
                param($d)
                if (& $isInstallDir $d) { return $false }
                foreach ($n in 'bint.exe', 'bint.cmd', 'bint.bat') {
                    if ([IO.File]::Exists("$d\$n")) { return $true }
                }
                return $false
            }

            # --- Xoá bản dựng từ mã nguồn ---
            foreach ($g in $goDirs) {
                $f = "$g\bint.exe"
                if (-not [IO.File]::Exists($f) -or (& $isInstallDir $g)) { continue }
                if ($env:BINT_KEEP_SOURCE_BUILD -eq '1') {
                    Write-Host "bint-install: BINT_KEEP_SOURCE_BUILD=1: keeping $f"
                    continue
                }
                try {
                    Remove-Item -LiteralPath $f -Force
                    Write-Host "bint-install: removed source build $f"
                } catch {
                    # Đang chạy: không xoá được nhưng đổi tên được.
                    try {
                        Remove-Item -LiteralPath "$f.old" -Force -ErrorAction SilentlyContinue
                        Move-Item -LiteralPath $f -Destination "$f.old" -Force
                        Write-Host "bint-install: removed source build $f (in use, renamed to $f.old)"
                    } catch {
                        Write-Warning "bint-install: cannot remove $f ($($_.Exception.Message)). Close programs using it and delete it"
                    }
                }
            }

            # --- PATH ---
            if ($env:BINT_NO_MODIFY_PATH -eq '1') {
                Write-Host "bint-install: BINT_NO_MODIFY_PATH=1: PATH not modified. Add $dir to PATH yourself"
            } else {
                # Đưa thư mục cài lên trước mục đầu tiên là thư mục bin của Go hoặc chứa một bint khác.
                # Trả về chuỗi PATH mới, hoặc $null nếu không cần đổi. $atFront: vị trí khi chưa có trong PATH.
                $reorder = {
                    param([string]$path, [bool]$atFront)
                    $list = @(if ($path -ne '') { $path -split ';' })
                    $mine = -1
                    $blocker = -1
                    for ($i = 0; $i -lt $list.Count; $i++) {
                        $x = & $expand $list[$i]
                        if (-not $x) { continue }
                        if ($x -ieq (& $expand $dir) -or (& $isInstallDir $x)) {
                            if ($mine -lt 0) { $mine = $i }
                        } elseif ($blocker -lt 0 -and (($goDirs -contains $x) -or (& $hasOtherBint $x))) {
                            $blocker = $i
                        }
                    }
                    if ($mine -ge 0 -and ($blocker -lt 0 -or $mine -lt $blocker)) { return $null }
                    # Giữ nguyên chữ của mục đã có (vd %LOCALAPPDATA%\...).
                    $entry = if ($mine -ge 0) { $list[$mine] } else { $dir }
                    if ($mine -lt 0 -and $atFront) { return (@($entry) + $list) -join ';' }
                    if ($blocker -lt 0) {
                        if ($path.Trim() -eq '') { return $entry }
                        return $path.TrimEnd(';') + ';' + $entry
                    }
                    $out = New-Object System.Collections.Generic.List[string]
                    for ($i = 0; $i -lt $list.Count; $i++) {
                        if ($i -eq $blocker) { $out.Add($entry) }
                        if ($i -ne $mine) { $out.Add($list[$i]) }
                    }
                    return $out -join ';'
                }

                # Sửa PATH người dùng trực tiếp trong registry: [Environment]::SetEnvironmentVariable đọc PATH đã bung
                # %VAR% rồi ghi lại dạng REG_SZ, làm hỏng các mục như %USERPROFILE%\bin của người dùng.
                $subkey = $env:BINT_ENV_SUBKEY
                if (-not $subkey) { $subkey = 'Environment' }
                $key = [Microsoft.Win32.Registry]::CurrentUser.CreateSubKey($subkey)
                try {
                    $current = [string]$key.GetValue('Path', '', [Microsoft.Win32.RegistryValueOptions]::DoNotExpandEnvironmentNames)
                    $kind = [Microsoft.Win32.RegistryValueKind]::ExpandString
                    if ($current -ne '') {
                        try { $kind = $key.GetValueKind('Path') } catch { }
                    }
                    $present = $false
                    foreach ($e in ($current -split ';')) {
                        if ($e.Trim() -ne '' -and ([Environment]::ExpandEnvironmentVariables((& $norm $e)) -ieq $wantPath)) { $present = $true }
                    }
                    $new = & $reorder $current $false
                    if ($null -eq $new) {
                        Write-Host "bint-install: $dir is already in your user PATH"
                    } else {
                        $key.SetValue('Path', $new, $kind)
                        if ($present) {
                            Write-Host "bint-install: moved $dir ahead of other bint locations in your user PATH (new terminals will see it)"
                        } else {
                            Write-Host "bint-install: added $dir to your user PATH (new terminals will see it)"
                        }
                        if ($subkey -eq 'Environment') {
                            # Báo cho Explorer và các tiến trình khác nạp lại môi trường: SetEnvironmentVariable phát
                            # WM_SETTINGCHANGE, và xoá một biến không tồn tại thì không đổi gì khác.
                            try { [Environment]::SetEnvironmentVariable('BINT_INSTALL_REFRESH', $null, 'User') } catch { }
                        }
                    }
                } finally {
                    $key.Close()
                }

                # Phiên hiện tại: dùng được ngay không cần mở terminal mới.
                $session = & $reorder $env:Path $true
                if ($null -ne $session) { $env:Path = $session }
            }

            # --- Cảnh báo bản che khuất ---
            # PATH hệ thống đứng trước PATH người dùng trong terminal mới, nên xét riêng.
            $shadows = @()
            foreach ($list in @([Environment]::GetEnvironmentVariable('Path', 'Machine'), $env:Path)) {
                foreach ($e in ([string]$list -split ';')) {
                    $x = & $expand $e
                    if (-not $x) { continue }
                    if (& $isInstallDir $x) { break }
                    if (& $hasOtherBint $x) { $shadows += $x }
                }
            }
            foreach ($x in @($shadows | Select-Object -Unique)) {
                $f = @('bint.exe', 'bint.cmd', 'bint.bat' | ForEach-Object { "$x\$_" } | Where-Object { [IO.File]::Exists($_) })[0]
                Write-Warning "bint-install: $f shadows the new $destFull. Delete or rename it, or put $dir before $x in PATH (system PATH entries need an administrator)"
            }

            # --- Báo phiên bản ---
            try {
                $out = & $destFull --version 2>&1 | Out-String
                Write-Host ("bint-install: " + $out.Trim())
            } catch {
                Write-Warning "bint-install: installed, but '$dest --version' failed: $($_.Exception.Message)"
            }
            $found = @(Get-Command bint -CommandType Application -ErrorAction SilentlyContinue)
            if ($found.Count -eq 0) {
                Write-Warning "bint-install: 'bint' is not found in PATH of this session"
            } else {
                $path = $found[0].Source
                try {
                    $out = (& $path --version 2>&1 | Out-String).Trim()
                } catch {
                    $out = "--version failed: $($_.Exception.Message)"
                }
                if ((Split-Path -Leaf $path) -ieq 'bint.exe' -and (& $isInstallDir (Split-Path -Parent $path))) {
                    Write-Host "bint-install: 'bint' resolves to ${path}: $out"
                } else {
                    Write-Warning "bint-install: 'bint' resolves to $path ($out), not the installed $destFull"
                }
            }
        } finally {
            Remove-Item -LiteralPath "$fullDir\$probe" -Force -ErrorAction SilentlyContinue
        }
    } finally {
        Remove-Item -LiteralPath $tmp -Recurse -Force -ErrorAction SilentlyContinue
    }
}
