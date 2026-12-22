"""Stage a native desktop release from an unmodified, pinned Harbor source tree."""
import os, pathlib, subprocess, sys, zipfile, json, hashlib, tempfile, platform
from pathlib import Path
sys.path.insert(0, str(Path('scripts').resolve()))
from package_release import release_ldflags
version = 'v1.2.0'
revision = 'f7663e333a82e6766d603cbd271b77066818c0cc'
def read(*args):
    return subprocess.check_output(args, text=True).strip()
def build(dest):
    dest.mkdir(exist_ok=True, parents=True)
    assert read('git','rev-parse','HEAD') == revision
    assert not read('git','status','--porcelain')
    arch = read('go','env','GOHOSTARCH')
    assert arch in ['arm64','amd64'] and read('go','env','GOARCH') == arch
    assert platform.machine().lower() in ([arch] if arch == 'arm64' else ['amd64','x86_64'])
    assert read('go','env','GOVERSION') == 'go1.26.12'
    assert read('go','env','GOOS') == 'windows'
    target='windows/'+arch
    meta=dict(version=version,channel='stable',variant='Windows desktop',revision=revision,modified=False,target=target,toolchain='go1.26.12',publisher_signed=False)
    archive=dest/f'harbor-{version}-desktop-windows-{arch}.zip'
    with tempfile.TemporaryDirectory(prefix='harbor-dist-') as d:
        tmp=Path(d)
        source=tmp/'source'
        subprocess.run(['git','archive','--format=zip','--output='+str(tmp/'source.zip'),revision],check=True)
        with zipfile.ZipFile(tmp/'source.zip') as z:
            z.extractall(source)
        cfg=source/'wails.json'
        wc=json.loads(cfg.read_text(encoding='utf8'))
        wc['info'].update(productVersion=version[1:],comments='Harbor for Windows')
        cfg.write_text(json.dumps(wc,indent=2),encoding='utf8')
        info=source/'build/windows/info.json'
        ri=json.loads(info.read_text(encoding='utf8'))
        ri['fixed']['product_version']=ri['fixed']['file_version']
        fields=ri['info']['0000']
        fields['FileVersion']=fields['ProductVersion']
        info.write_text(json.dumps(ri,indent=2),encoding='utf8')
        exe='harbor-desktop.exe'
        subprocess.run(['go','run','github.com/wailsapp/wails/v2/cmd/wails@v2.15.0','build','-platform',target,'-o',exe,'-tags','desktop','-s','-skipbindings','-trimpath','-webview2','error','-ldflags',release_ldflags(version,revision,False)],cwd=source,check=True)
        readme=f"""Harbor {version} for {target}

Harbor for Windows requires the Microsoft Edge WebView2 Runtime.
This portable ZIP is unsigned.

1. Compare the ZIP to its entry in SHA256SUMS. The checksum verifies
   file integrity and cannot establish publisher identity.
2. Read UPGRADE.md. Finish pending transfers, close Harbor and back up
   the settings database and its transfers directory together.
   Keep the same Windows account and database location when upgrading.
3. Extract the ZIP into a new folder and open harbor-desktop.exe.
   Close one edition before using the other with the same settings.

Harbor stores settings in ~/.harbor/profiles.db by default. Credentials
stay in Windows Credential Manager. Use --db with a separate database
for testing. The desktop window remembers its placement on normal exit.

See build-info.json for the version and source revision, LICENSE for
Harbor and THIRD_PARTY_NOTICES.txt for upstream notices.
"""
        files={n:(source/n).read_bytes() for n in ['LICENSE','UPGRADE.md','THIRD_PARTY_NOTICES.txt']}
        files[exe]=(source/'build/bin'/exe).read_bytes()
        files['build-info.json']=(json.dumps(meta,sort_keys=True,indent=2)+'\n').encode()
        files['README.txt']=readme.encode()
        with zipfile.ZipFile(archive,'x') as z:
            for name,data in sorted(files.items()):
                entry=zipfile.ZipInfo(name,date_time=(1980,1,1,0,0,0))
                entry.create_system=3
                entry.external_attr=(0o100755 if name==exe else 0o100644)<<16
                z.writestr(entry,data,compress_type=zipfile.ZIP_DEFLATED,compresslevel=9)
    with zipfile.ZipFile(archive) as z:
        assert len(z.namelist())==6 and set(z.namelist())==set(files)
        assert z.testzip() is None
        z.extractall(dest.parent/'desktop')
    binary=dest.parent/'desktop'/exe
    actual=read(str(binary),'--version')
    assert actual==f'Harbor {version} ({revision[:12]}; go1.26.12; {target})',actual
    print(actual)
    print(hashlib.sha256(archive.read_bytes()).hexdigest(),archive.name)
if __name__ == '__main__':
    build(Path(sys.argv[1]).resolve())
