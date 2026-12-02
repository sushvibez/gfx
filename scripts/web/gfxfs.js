// gfxfs: a read-only, fetch-backed file system for gfx wasm programs.
//
// Go's js/wasm runtime routes os.Open, os.ReadFile, os.Stat and os.ReadDir
// through globalThis.fs with Node-style callbacks. The stub wasm_exec.js
// installs in a browser answers ENOSYS, so every loader that reads a file
// (glTF, textures, fonts, .gml) failed on the web. This file replaces that
// stub with one that serves paths over HTTP, so the same Go code loads the
// same relative paths in the browser as on desktop.
//
// Load it after wasm_exec.js and await gfxfs.ready() before go.run:
//
//   <script src="wasm_exec.js"></script>
//   <script src="gfxfs.js"></script>
//   await gfxfs.ready();            // or gfxfs.ready({ base: "/assets/" })
//
// Paths: the working directory is "/", so a program's "../build/x.glb" and
// "build/x.glb" are both "/build/x.glb", fetched from <base>build/x.glb.
// base defaults to "fs/" next to the page.
//
// Directories: Stat and ReadDir on directories need <base>manifest.json,
// {"files": {"/build/x.glb": 1234, ...}} (path -> size), which
// scripts/build-web.sh writes when GFX_WEB_FS names directories to serve.
// With a manifest, stat answers without a request and missing paths fail
// fast with ENOENT; without one, stat fetches the file to learn its size.
//
// Writes fail with EROFS (stdout and stderr still reach the console).
// Files are fetched whole on first open and cached for the page's life.
(function () {
  "use strict";
  const S_IFREG = 0o100000, S_IFDIR = 0o040000;
  // Node's values, so Go's syscall package decodes open flags as on Node.
  const constants = { O_RDONLY: 0, O_WRONLY: 1, O_RDWR: 2, O_CREAT: 64, O_EXCL: 128,
    O_TRUNC: 512, O_APPEND: 1024, O_DIRECTORY: 65536 };
  const WRITE_FLAGS = constants.O_WRONLY | constants.O_RDWR | constants.O_CREAT |
    constants.O_TRUNC | constants.O_APPEND;

  const prev = globalThis.fs; // wasm_exec's stub: keeps console output for fd 1/2
  const cfg = { base: null, manifest: false };
  const files = new Map(); // path -> size, from the manifest
  const dirs = new Map(); // path -> Set of entry names, from the manifest
  const cache = new Map(); // path -> Promise<Uint8Array>
  const fds = new Map(); // fd -> {path, data?, isDir, pos}
  let nextFd = 100;

  const err = (code) => { const e = new Error(code); e.code = code; return e; };
  const enosys = (...a) => a[a.length - 1](err("ENOSYS"));
  const erofs = (...a) => a[a.length - 1](err("EROFS"));

  function norm(p) {
    const out = [];
    for (const s of String(p).split("/")) {
      if (!s || s === ".") continue;
      if (s === "..") out.pop(); else out.push(s);
    }
    return "/" + out.join("/");
  }
  function urlOf(p) {
    return cfg.base + p.slice(1).split("/").map(encodeURIComponent).join("/");
  }
  function addFile(p, size) {
    files.set(p, size);
    for (let d = p; d !== "/";) {
      const i = d.lastIndexOf("/");
      const parent = i === 0 ? "/" : d.slice(0, i);
      if (!dirs.has(parent)) dirs.set(parent, new Set());
      dirs.get(parent).add(d.slice(i + 1));
      d = parent;
    }
  }
  function statOf(isDir, size) {
    return { dev: 0, ino: 0, mode: isDir ? (S_IFDIR | 0o555) : (S_IFREG | 0o444), nlink: 1,
      uid: 0, gid: 0, rdev: 0, size, blksize: 4096, blocks: Math.ceil(size / 512),
      atimeMs: 0, mtimeMs: 0, ctimeMs: 0, isDirectory: () => isDir };
  }
  function load(p) {
    let pr = cache.get(p);
    if (!pr) {
      pr = fetch(urlOf(p)).then((r) => {
        if (!r.ok) throw err("ENOENT");
        return r.arrayBuffer();
      }).then((b) => new Uint8Array(b));
      pr.catch(() => cache.delete(p)); // a failed fetch may be retried
      cache.set(p, pr);
    }
    return pr;
  }
  async function stat(p) {
    if (dirs.has(p)) return statOf(true, 0);
    if (files.has(p)) return statOf(false, files.get(p));
    if (cfg.manifest) throw err("ENOENT");
    return statOf(false, (await load(p)).length);
  }
  const call = (promise, cb) => promise.then((v) => cb(null, v), (e) => cb(e.code ? e : err("ENOENT")));

  const fs = {
    constants,
    writeSync(fd, buf) {
      if (fd === 1 || fd === 2) return prev.writeSync(fd, buf);
      throw err("EBADF");
    },
    write(fd, buf, offset, length, position, cb) {
      if (fd === 1 || fd === 2) return prev.write(fd, buf, offset, length, position, cb);
      cb(err(fds.has(fd) ? "EROFS" : "EBADF"));
    },
    open(path, flags, mode, cb) {
      if (flags & WRITE_FLAGS) return cb(err("EROFS"));
      const p = norm(path);
      if (dirs.has(p)) {
        const fd = nextFd++;
        fds.set(fd, { path: p, isDir: true, pos: 0 });
        return cb(null, fd);
      }
      if (flags & constants.O_DIRECTORY) return cb(err(files.has(p) ? "ENOTDIR" : "ENOENT"));
      if (cfg.manifest && !files.has(p)) return cb(err("ENOENT"));
      call(load(p).then((data) => {
        const fd = nextFd++;
        fds.set(fd, { path: p, data, isDir: false, pos: 0 });
        return fd;
      }), cb);
    },
    read(fd, buffer, offset, length, position, cb) {
      const f = fds.get(fd);
      if (!f) return cb(err("EBADF"));
      if (f.isDir) return cb(err("EISDIR"));
      const at = position === null || position === undefined ? f.pos : position;
      const n = Math.max(0, Math.min(length, f.data.length - at));
      buffer.set(f.data.subarray(at, at + n), offset);
      if (position === null || position === undefined) f.pos += n;
      cb(null, n);
    },
    close(fd, cb) { cb(fds.delete(fd) || fd <= 2 ? null : err("EBADF")); },
    fstat(fd, cb) {
      const f = fds.get(fd);
      if (!f) return cb(err("EBADF"));
      cb(null, f.isDir ? statOf(true, 0) : statOf(false, f.data.length));
    },
    stat(path, cb) { call(stat(norm(path)), cb); },
    lstat(path, cb) { call(stat(norm(path)), cb); },
    readdir(path, cb) {
      const p = norm(path);
      if (dirs.has(p)) return cb(null, [...dirs.get(p)].sort());
      cb(err(files.has(p) ? "ENOTDIR" : (cfg.manifest ? "ENOENT" : "ENOSYS")));
    },
    readlink(path, cb) { cb(err("EINVAL")); },
    fsync(fd, cb) { cb(null); },
    chmod: erofs, chown: erofs, fchmod: erofs, fchown: erofs, lchown: erofs, ftruncate: erofs,
    link: erofs, mkdir: erofs, rename: erofs, rmdir: erofs, symlink: erofs, truncate: erofs,
    unlink: erofs, utimes: erofs,
  };
  void enosys;

  async function ready(opts = {}) {
    cfg.base = new URL(opts.base || "fs/", document.baseURI).href;
    try {
      const r = await fetch(cfg.base + "manifest.json");
      if (r.ok) {
        const m = await r.json();
        for (const [p, size] of Object.entries(m.files || {})) addFile(norm(p), size);
        cfg.manifest = true;
      }
    } catch (_) { /* no manifest: files only, fetched on demand */ }
    globalThis.fs = fs;
    // wasm_exec's process.cwd throws, which panics os.Getwd / filepath.Abs.
    if (globalThis.process) {
      try { globalThis.process.cwd(); } catch (_) { globalThis.process.cwd = () => "/"; }
    }
    return { base: cfg.base, manifest: cfg.manifest, files: files.size };
  }

  globalThis.gfxfs = { ready, norm };
})();
