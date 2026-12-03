"""修正 fpk 包内 Linux 权限位。

fnpack 在非 Linux 平台打包时会把所有文件写成 0666，导致 cmd 脚本和二进制
在 fnOS 上不可执行。本脚本重打包外层 tar.gz，并把 cmd/* 与 app 内二进制设为 0755。

用法： python tools/repack.py <路径/xxx.fpk>
"""
import io
import os
import sys
import tarfile

EXEC_PATHS = {
    "cmd/main", "cmd/install_init", "cmd/install_callback", "cmd/upgrade_init",
    "cmd/upgrade_callback", "cmd/uninstall_init", "cmd/uninstall_callback",
    "cmd/config_init", "cmd/config_callback",
}


def normalize(tf):
    out = []
    for m in tf.getmembers():
        mode = 0o755 if m.isdir() else 0o644
        name = m.name.lstrip("./")
        if name in EXEC_PATHS or name.startswith("signcenter-"):
            mode = 0o755
        out.append((name, m, mode))
    return out


def rebuild_inner(data):
    src = tarfile.open(fileobj=io.BytesIO(data), mode="r:gz")
    entries = []
    for name, m, mode in normalize(src):
        if m.isfile() and name.startswith("signcenter-"):
            mode = 0o755
        payload = src.extractfile(m).read() if m.isfile() else None
        entries.append((name, m.isdir(), mode, payload))
    buf = io.BytesIO()
    with tarfile.open(fileobj=buf, mode="w:gz") as out:
        for name, isdir, mode, payload in entries:
            ti = tarfile.TarInfo(name)
            ti.mode = mode
            ti.uid = ti.gid = 0
            ti.uname = ti.gname = ""
            ti.mtime = 1700000000
            if isdir:
                ti.type = tarfile.DIRTYPE
                out.addfile(ti)
            else:
                ti.size = len(payload or b"")
                out.addfile(ti, io.BytesIO(payload or b""))
    return buf.getvalue()


def main():
    path = sys.argv[1] if len(sys.argv) > 1 else "com.yl.signcenter.fpk"
    tmp = path + ".tmp"
    src = tarfile.open(path, "r:gz")
    entries = []
    for name, m, mode in normalize(src):
        if name == "app.tgz":
            entries.append((name, False, 0o644, rebuild_inner(src.extractfile(m).read())))
        elif m.isdir():
            entries.append((name, True, mode, None))
        else:
            entries.append((name, False, mode, src.extractfile(m).read()))
    src.close()
    with tarfile.open(tmp, "w:gz", format=tarfile.USTAR_FORMAT) as out:
        for name, isdir, mode, payload in entries:
            ti = tarfile.TarInfo(name)
            ti.mode = mode
            ti.uid = ti.gid = 0
            ti.uname = ti.gname = ""
            ti.mtime = 1700000000
            if isdir:
                ti.type = tarfile.DIRTYPE
                out.addfile(ti)
            else:
                ti.size = len(payload or b"")
                out.addfile(ti, io.BytesIO(payload or b""))
    os.replace(tmp, path)
    print("repacked:", path, os.path.getsize(path))


main()
