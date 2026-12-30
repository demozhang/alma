/*!
 * cos_voice.js — 浏览器内本地语音识别（TinyASR 适配件，供 COS 工作台/助手输入框用）。
 *
 * 许可：GPL-3.0（与上游一致，见同目录 NOTICE）。
 * 上游来源：
 *   - HuggingFace Space mrfakename/tinyasr（GPL-3.0）：models.js 语言分组、mic.js 麦克风处理器、
 *     worker.js 转写 worker 的整体结构，这里做了适配套用。
 *   - 作者库 dkaraush/tinyasr（GPL-3.0）：TinyASR WebAssembly 构建（tinyasr.wasm / tinyasr-relaxed.wasm，
 *     由 Go 端 go:embed 注入，本文件不下载 wasm）。
 *   - 模型 TelegramMessenger/TinyASR：按可配置的 modelBase 从本地镜像/内网/CDN 加载（本文件不写死直连地址）。
 *
 * 只做三件事：getUserMedia 录音 → 浏览器内 TinyASR WASM 转写 → 把文本/状态回给 Go。
 * 音频与转写全程在浏览器内完成，不上传任何音频。
 *
 * 对外暴露 window.cosVoice：
 *   start({ modelBase, wasmRelaxed, wasmPlain, lang, onEvent })  开始录音（用户手势内调用）
 *   stop()   停止并转写
 *   cancel() 取消并释放麦克风
 * onEvent(kind, data) 回发：kind ∈ status|download|final|error。
 */
(function () {
  "use strict";

  // -------------------------------------------------------------------------
  // 语言分组（models.js，源自 TelegramMessenger/TinyASR，GPL-3.0）。
  // HUB 不再写死：转写 worker 初始化时由 modelBase 指定。
  // -------------------------------------------------------------------------
  const PACKS = {
    "en-ru-uk": [["en", "English", ""], ["ru", "Russian", "Русский"], ["uk", "Ukrainian", "Українська"]],
    "en-es-it-pt": [["es", "Spanish", "Español"], ["it", "Italian", "Italiano"], ["pt", "Portuguese", "Português"]],
    "fr-de": [["fr", "French", "Français"], ["de", "German", "Deutsch"]],
    "nl-sv-no-da-is-af": [["nl", "Dutch", "Nederlands"], ["sv", "Swedish", "Svenska"], ["no-Bokmål", "Norwegian Bokmål", "Norsk bokmål"],
      ["no-Nynorsk", "Norwegian Nynorsk", "Norsk nynorsk"], ["da", "Danish", "Dansk"], ["is", "Icelandic", "Íslenska"], ["af", "Afrikaans", ""]],
    "pl-cs-sk": [["pl", "Polish", "Polski"], ["cs", "Czech", "Čeština"], ["sk", "Slovak", "Slovenčina"]],
    "bg-sr-hr-bs-sl-mk": [["bg", "Bulgarian", "Български"], ["sr", "Serbian (Cyrillic)", "Српски"], ["sr_latn", "Serbian (Latin)", "Srpski"],
      ["hr", "Croatian", "Hrvatski"], ["bs", "Bosnian", "Bosanski"], ["sl", "Slovenian", "Slovenščina"], ["mk", "Macedonian", "Македонски"]],
    "hu-fi-et": [["hu", "Hungarian", "Magyar"], ["fi", "Finnish", "Suomi"], ["et", "Estonian", "Eesti"]],
    "ro-sq": [["ro", "Romanian", "Română"], ["sq", "Albanian", "Shqip"]],
    "lt-lv": [["lt", "Lithuanian", "Lietuvių"], ["lv", "Latvian", "Latviešu"]],
    "el": [["el", "Greek", "Ελληνικά"]],
    "be": [["be", "Belarusian", "Беларуская"]],
    "ka-hy": [["ka", "Georgian", "ქართული"], ["hy", "Armenian", "Հայերեն"]],
    "tr-az": [["tr", "Turkish", "Türkçe"], ["az", "Azerbaijani", "Azərbaycan dili"]],
    "ku": [["ku-Kurmanji", "Kurdish (Kurmanji)", "Kurmancî"], ["ku-Sorani", "Kurdish (Sorani)", "کوردیی ناوەندی"]],
    "fa": [["fa", "Persian", "فارسی"]],
    "he": [["he", "Hebrew", "עברית"]],
    "ar": [["ar", "Arabic", "العربية"], ["ar-EG", "Arabic (Egypt)", ""], ["ar-Levantine", "Arabic (Levantine)", ""], ["ar-Gulf", "Arabic (Gulf)", ""],
      ["ar-IQ", "Arabic (Iraq)", ""], ["ar-MA", "Arabic (Morocco)", ""], ["ar-DZ", "Arabic (Algeria)", ""], ["ar-TN", "Arabic (Tunisia)", ""],
      ["ar-LY", "Arabic (Libya)", ""], ["ar-SD", "Arabic (Sudan)", ""], ["ar-YE", "Arabic (Yemen)", ""], ["ar-MR", "Arabic (Mauritania)", ""]],
    "am": [["am", "Amharic", "አማርኛ"]],
    "kk-ky": [["kk", "Kazakh", "Қазақша"], ["ky", "Kyrgyz", "Кыргызча"]],
    "uz": [["uz-Latn", "Uzbek (Latin)", "Oʻzbekcha"], ["uz-Latin-Russian", "Uzbek (Latin, with Russian)", ""], ["uz-Cyrl", "Uzbek (Cyrillic)", "Ўзбекча"]],
    "tt-ba": [["tt", "Tatar", "Татарча"], ["ba", "Bashkir", "Башҡортса"]],
    "tg": [["tg", "Tajik", "Тоҷикӣ"]],
    "tk": [["tk", "Turkmen", "Türkmençe"]],
    "mn": [["mn", "Mongolian", "Монгол"]],
    "zh": [["zh-Hans", "Chinese (Simplified)", "简体中文"], ["zh-Hant", "Chinese (Traditional)", "繁體中文"]],
    "yue": [["yue", "Cantonese", "廣東話"]],
    "ja": [["ja", "Japanese", "日本語"], ["ja-Hira", "Japanese (hiragana)", "ひらがな"], ["ja-Kana", "Japanese (katakana)", "カタカナ"]],
    "ko": [["ko", "Korean", "한국어"]],
    "vi": [["vi", "Vietnamese", "Tiếng Việt"]],
    "th-lo": [["th", "Thai", "ไทย"], ["lo", "Lao", "ລາວ"]],
    "en-km": [["km", "Khmer", "ខ្មែរ"]],
    "my": [["my", "Burmese", "မြန်မာ"]],
    "id-ms": [["id", "Indonesian", "Bahasa Indonesia"], ["ms", "Malay", "Bahasa Melayu"]],
    "hi-mr-ur": [["hi", "Hindi", "हिन्दी"], ["hi-Deva", "Hindi (Devanagari only)", ""], ["mr", "Marathi", "मराठी"], ["mr-Deva", "Marathi (Devanagari only)", ""],
      ["ur", "Urdu", "اردو"]],
    "bn": [["bn", "Bengali", "বাংলা"]],
    "gu-bn-pa-si-or-as": [["gu", "Gujarati", "ગુજરાતી"], ["pa", "Punjabi", "ਪੰਜਾਬੀ"], ["si", "Sinhala", "සිංහල"], ["or", "Odia", "ଓଡ଼ିଆ"], ["as", "Assamese", "অসমীয়া"]],
    "ta-te-kn-ml": [["ta", "Tamil", "தமிழ்"], ["te", "Telugu", "తెలుగు"], ["kn", "Kannada", "ಕನ್ನಡ"], ["ml", "Malayalam", "മലയാളം"]],
  };
  const LANGS = {};
  for (const [pack, list] of Object.entries(PACKS)) for (const [code, name, own] of list) LANGS[code] = { code, pack, name, own };
  const DETECTABLE = Object.keys(LANGS).filter((c) => !/^(sr_latn|no-Nynorsk|uz-(Latin-Russian|Cyrl)|zh-Hant|ja-.*|ar-.*|(hi|mr)-Deva)$/.test(c));

  const langName = (code) => LANGS[code]?.name ?? code;
  const packName = (pack, lang) => {
    const mine = lang && LANGS[lang]?.pack === pack ? lang : undefined;
    return LANGS[mine]?.pack === pack ? langName(mine) : langName(PACKS[pack][0][0]);
  };

  // -------------------------------------------------------------------------
  // 麦克风处理器（mic.js，源自 dkaraush/tinyasr，GPL-3.0）：设备采样率 → 16 kHz，40ms 一片。
  // -------------------------------------------------------------------------
  const MIC_PROCESSOR = `registerProcessor("mic", class extends AudioWorkletProcessor {
  constructor() { super(); this.r = sampleRate / 16000; this.t = 0; this.p = 0; this.q = 0; this.o = []; }
  process(inputs) {
    const c = inputs[0][0];
    if (!c) return true;
    const r = this.r, n = c.length, x = new Float32Array(n);
    for (let j = 0; j < n; j++) {
      const a = j > 0 ? c[j - 1] : this.p, b = c[j], d = j + 1 < n ? c[j + 1] : c[j];
      x[j] = r >= 2 ? (a + b + d) / 3 : b;
    }
    let t = this.t;
    while (t < n - 1) {
      const k = Math.floor(t), a = k < 0 ? this.q : x[k];
      this.o.push(a + (x[k + 1] - a) * (t - k)); t += r;
    }
    this.t = t - n; this.p = c[n - 1]; this.q = x[n - 1];
    if (this.o.length >= 640) { const o = Float32Array.from(this.o); this.o = []; this.port.postMessage(o, [o.buffer]); }
    return true;
  }
});`;

  // -------------------------------------------------------------------------
  // 转写 worker（worker.js 适配，源自 dkaraush/tinyasr，GPL-3.0）。
  // 只保留文件模式（整段转写，更准）+ 自动语种检测；去掉直播会话与字幕时间轴。
  // 单线程 WebAssembly 路径，不依赖 SharedArrayBuffer / COOP-COEP。
  // -------------------------------------------------------------------------
  const WORKER_SRC = `
const SR = 16000, FILE_BEAM = 4;
const CACHE = "cos-voice-tinyasr";
let x = null, MEM, HUB = "";
let vad, para, lid = 0;
const packs = {};
const using = new Map();
const KEEP = 4;
let job = 0;
let WASM_RELAXED = null, WASM_PLAIN = null;
let initDone = null;

const post = (type, data = {}) => postMessage({ type, job, ...data });
const mem = () => new Uint8Array(MEM.buffer);

function str(p) { if (!p) return null; const m = mem(); let e = p; while (m[e]) e++; return new TextDecoder().decode(m.slice(p, e)); }
function put(b) { const p = x.tinyasr_alloc(b.length); mem().set(b, p); return [p, b.length]; }
const cstr = (s) => put(new TextEncoder().encode(s + "\\0"));
const free = ([p, n]) => x.tinyasr_dealloc(p, n);
function withPcm(a, f) {
  const p = x.tinyasr_alloc(a.length * 4);
  new Float32Array(MEM.buffer, p, a.length).set(a);
  try { return f(p); } finally { x.tinyasr_dealloc(p, a.length * 4); }
}
function checked(f, what) {
  const err = x.tinyasr_alloc(512); mem()[err] = 0;
  const p = f(err, 512), e = str(err);
  x.tinyasr_dealloc(err, 512);
  if (!p) throw new Error(e || what);
  return p;
}

async function download(name, onBytes) {
  const url = HUB + name + ".gz";
  let cache = null;
  try { cache = await caches.open(CACHE); } catch {}
  let gz = null;
  try { const hit = await cache?.match(url); if (hit) gz = await hit.arrayBuffer(); } catch {}
  if (!gz) {
    const blob = await fetchAll(url, onBytes);
    gz = await blob.arrayBuffer();
    try { await cache?.put(url, new Response(blob)); } catch {}
  }
  const b = new Uint8Array(gz);
  if (b[0] !== 0x1f || b[1] !== 0x8b) return b;
  try { return new Uint8Array(await new Response(new Blob([gz]).stream().pipeThrough(new DecompressionStream("gzip"))).arrayBuffer()); }
  catch { await cache?.delete(url); throw new Error("模型下载损坏，请重试。"); }
}
async function fetchAll(url, onBytes) {
  const r = await fetch(url);
  if (!r.ok) throw new Error("HTTP " + r.status);
  const total = +r.headers.get("content-length") || 0;
  const reader = r.body.getReader();
  const parts = []; let got = 0;
  for (;;) {
    const { done, value } = await reader.read();
    if (done) break;
    parts.push(value); got += value.length;
    onBytes?.(got, total);
  }
  return new Blob(parts);
}

let wanted = null;
function loadPack(pack) {
  wanted = pack;
  const old = packs[pack];
  if (old) { delete packs[pack]; return packs[pack] = old; }
  return packs[pack] = (async () => {
    const buf = await download(pack + ".tzf", (loaded, total) => pack === wanted && post("download", { pack, loaded, total }));
    if (pack === wanted) post("downloaded", { pack });
    const a = put(buf), v = put(vad);
    try {
      const m = checked((e, n) => x.tinyasr_load(a[0], a[1], v[0], v[1], e, n), "模型加载失败");
      const p = put(para);
      try { checked((e, n) => x.tinyasr_set_para(m, p[0], p[1], e, n), "段落模型加载失败"); } finally { free(p); }
      return m;
    } finally { free(a); free(v); }
  })().catch((err) => { delete packs[pack]; throw err; });
}
const hold = (m) => { using.set(m, (using.get(m) || 0) + 1); return m; };
const release = (m) => { const n = using.get(m) - 1; if (n) using.set(m, n); else using.delete(m); };
async function trim() {
  for (const k of Object.keys(packs).slice(0, -KEEP)) {
    const p = packs[k], m = await p.catch(() => 0);
    if (m && packs[k] === p && !using.has(m)) { delete packs[k]; x.tinyasr_free(m); }
  }
}

// 引擎：只用单线程构建（relaxed SIMD 优先，其次普通 SIMD）。多线程需 COOP/COEP，本版不做。
async function wasm() {
  for (const b of [WASM_RELAXED, WASM_PLAIN]) {
    if (b && WebAssembly.validate(b)) return b;
  }
  throw new Error("浏览器无法运行语音模型（需要 WebAssembly SIMD）。");
}
async function startEngine() {
  const now = () => performance.now() / 1000;
  x = new WebAssembly.Instance(new WebAssembly.Module(await wasm()), { env: { now } }).exports;
  MEM = x.memory;
}
async function init(modelBase, wasmRelaxed, wasmPlain) {
  HUB = modelBase;
  WASM_RELAXED = wasmRelaxed; WASM_PLAIN = wasmPlain;
  const [, v, p, l] = await Promise.all([startEngine(), download("silero_vad.onnx"), download("tinypar.tpar"), download("tinylid.bin")]);
  vad = v; para = p;
  const b = put(l), vb = put(vad);
  lid = x.tinylid_load(b[0], b[1]);
  if (!lid) throw new Error("语言检测器加载失败");
  if (x.tinylid_set_vad(lid, vb[0], vb[1]) !== 0) throw new Error("语音检测器加载失败");
  free(b); free(vb);
}

function detect(a) {
  const c = cstr(DETECTABLE.join(",")), out = x.tinyasr_alloc(48);
  try {
    const rc = withPcm(a, (p) => x.tinylid_detect(lid, p, a.length, c[0], out, 32, out + 32));
    return rc === 1 ? { lang: str(out), p: new Float32Array(MEM.buffer, out + 32, 1)[0] } : null;
  } finally { free(c); x.tinyasr_dealloc(out, 48); }
}

const isBreak = (w) => /^\\n+$/.test(w.text);
const glue = (prev, w) => (!prev || w.join || isBreak(w) || isBreak(prev) ? "" : " ");
function wordsToText(ws) {
  let s = "", prev = null;
  for (const w of ws) { s += glue(prev, w) + w.text; prev = w; }
  return s.trim();
}

const tick = () => new Promise((r) => setTimeout(r, 0));
async function transcribe(id, pcm, lang) {
  let found = null;
  if (lang === "auto") {
    post("stage", { stage: "detect" });
    await tick();
    found = detect(pcm.subarray(0, 60 * SR));
    for (let off = 60 * SR; !found && off < pcm.length; off += 60 * SR) {
      await tick(); if (id !== job) return;
      found = detect(pcm.subarray(off, off + 60 * SR));
    }
    if (!found) { post("final", { text: "", lang: null }); return; }
    lang = found.lang;
  }
  post("language", { lang, p: found?.p });
  const m = await loadPack(LANGS[lang].pack);
  if (id !== job) return;
  hold(m);
  post("stage", { stage: "transcribe" });
  const l = cstr(lang);
  let f, words = [];
  try {
    try { f = checked((e, n) => x.tinyasr_file_new(m, l[0], FILE_BEAM, e, n), "转写无法开始"); } finally { free(l); }
    const drain = () => { for (let r; (r = x.tinyasr_file_next(f));) words.push(...JSON.parse(str(r))); };
    const STEP = 5 * SR;
    for (let off = 0; off < pcm.length; off += STEP) {
      const c = pcm.subarray(off, off + STEP);
      withPcm(c, (p) => x.tinyasr_file_push(f, p, c.length));
      drain();
      post("progress", { done: Math.min(1, (off + STEP) / pcm.length) });
      await tick(); if (id !== job) return;
    }
    x.tinyasr_file_finish(f); drain();
    post("final", { text: wordsToText(words), lang });
  } finally { if (f) x.tinyasr_file_free(f); release(m); await trim(); }
}

function ensureInit(modelBase, wasmRelaxed, wasmPlain) {
  if (!initDone) {
    initDone = init(modelBase, wasmRelaxed, wasmPlain)
      .then(() => post("ready", {}))
      .catch((err) => { initDone = null; post("error", { message: String(err?.message || err), fatal: true }); });
  }
  return initDone;
}

onmessage = ({ data: m }) => {
  if (m.type === "init") {
    ensureInit(m.modelBase, m.wasmRelaxed, m.wasmPlain);
  } else if (m.type === "transcribe") {
    job = m.job;
    (initDone || ensureInit()).then(() => transcribe(m.job, m.pcm, m.lang)).catch((err) => {
      if (m.job !== job) return;
      post("error", { message: String(err?.message || err) });
    });
  } else if (m.type === "cancel") {
    job = m.job;
  }
};
`;

  // -------------------------------------------------------------------------
  // 主线程桥：getUserMedia + AudioContext + AudioWorklet → 喂 worker。
  // -------------------------------------------------------------------------
  let worker = null;
  let rec = null;
  let onEvent = null;
  let lang = "auto";
  let startSeq = 0;
  let modelBase = "";
  let wasmRelaxed = null;
  let wasmPlain = null;

  function emit(kind, data) {
    try { onEvent && onEvent(kind, data); } catch (e) { /* noop */ }
  }

  function ensureWorker() {
    if (worker) return worker;
    const blob = new Blob([WORKER_SRC], { type: "text/javascript" });
    const url = URL.createObjectURL(blob);
    const w = new Worker(url);
    URL.revokeObjectURL(url);
    w.onmessage = ({ data: m }) => {
      switch (m.type) {
        case "ready": emit("status", "ready"); break;
        case "download": emit("download", JSON.stringify({ pack: m.pack, loaded: m.loaded, total: m.total, name: packName(m.pack, lang) })); break;
        case "language": emit("status", "language:" + (m.lang || "")); break;
        case "stage": emit("status", m.stage === "detect" ? "detect" : "transcribe"); break;
        case "final": emit("final", JSON.stringify({ text: m.text || "", lang: m.lang || "" })); break;
        case "error": emit("error", (m.message || "语音识别失败")); break;
        default: break;
      }
    };
    w.onerror = (e) => { e.preventDefault?.(); emit("error", "语音识别线程出错：" + (e.message || "未知错误")); };
    worker = w;
    return w;
  }

  function closeMic(m) { m?.stream.getTracks().forEach((t) => t.stop()); m?.ctx.close(); }

  async function openMic(onChunk) {
    const stream = await navigator.mediaDevices.getUserMedia({ audio: { echoCancellation: false, noiseSuppression: false, autoGainControl: false } });
    const ctx = new AudioContext();
    try {
      await ctx.audioWorklet.addModule(URL.createObjectURL(new Blob([MIC_PROCESSOR], { type: "text/javascript" })));
      const node = new AudioWorkletNode(ctx, "mic");
      node.port.onmessage = (e) => onChunk(e.data);
      ctx.createMediaStreamSource(stream).connect(node);
      node.connect(ctx.destination);
      if (ctx.state === "suspended") await ctx.resume();
    } catch (err) { closeMic({ stream, ctx }); throw err; }
    return { stream, ctx };
  }

  function start(opts) {
    opts = opts || {};
    lang = opts.lang || "auto";
    onEvent = opts.onEvent || null;
    modelBase = opts.modelBase || "";
    if (opts.wasmRelaxed) wasmRelaxed = opts.wasmRelaxed;
    if (opts.wasmPlain) wasmPlain = opts.wasmPlain;
    if (rec) return; // 已在录音，忽略重复 start
    if (!navigator.mediaDevices?.getUserMedia) { emit("error", "这个浏览器没有麦克风接口。"); return; }
    if (!window.isSecureContext) { emit("error", "语音输入需要 HTTPS 或 localhost 环境。"); return; }
    const w = ensureWorker();
    w.postMessage({ type: "init", modelBase: modelBase, wasmRelaxed: wasmRelaxed, wasmPlain: wasmPlain });
    const job = ++startSeq;
    const chunks = [];
    const r = rec = { job, mic: null, chunks: chunks };
    emit("status", "starting");
    const onChunk = (x) => {
      if (rec !== r) return;
      chunks.push(x);
    };
    openMic(onChunk).then((m) => {
      if (rec !== r) { closeMic(m); return; }
      r.mic = m;
      emit("status", "recording");
    }, (e) => {
      if (rec !== r) return;
      cancel();
      const msg = e && e.name === "NotAllowedError" ? "麦克风权限被拒绝，请在浏览器里允许后重试。"
        : (e && e.name === "NotFoundError" ? "没有找到麦克风设备。"
        : (e && e.name === "SecurityError" ? "语音输入需要 HTTPS 或 localhost 环境。"
        : "麦克风不可用：" + (e && e.message ? e.message : String(e))));
      emit("error", msg);
    });
  }

  function stop() {
    if (!rec) return;
    const r = rec;
    rec = null;
    closeMic(r.mic);
    emit("status", "transcribe");
    const n = (r.chunks || []).reduce((s, c) => s + c.length, 0);
    if (!n) { emit("final", JSON.stringify({ text: "", lang: "" })); return; }
    const pcm = new Float32Array(n);
    let k = 0;
    for (const c of r.chunks || []) { pcm.set(c, k); k += c.length; }
    const w = ensureWorker();
    w.postMessage({ type: "transcribe", job: r.job, pcm, lang }, [pcm.buffer]);
  }

  function cancel() {
    if (rec) {
      const r = rec;
      rec = null;
      closeMic(r.mic);
    }
    const w = worker;
    if (w) w.postMessage({ type: "cancel", job: ++startSeq });
    emit("status", "idle");
  }

  window.cosVoice = { start, stop, cancel };
})();
