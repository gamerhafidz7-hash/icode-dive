import type { LiveEvent } from './rpc';
import type { OverlayDebugEntry } from './overlay';

const actions: Record<string,string> = {
  observe: 'Periksa layar', observe_region: 'Periksa bagian layar', click: 'Klik tombol',
  dexter_act: 'Pilih objek di layar', scroll: 'Gulir halaman', type: 'Ketik teks',
  press: 'Tekan tombol', open_app: 'Buka aplikasi', open_url: 'Buka situs',
  list_windows: 'Cari jendela', focus_window: 'Pindah jendela', drag: 'Geser objek',
  act: 'Jalankan beberapa langkah', wait_for_change: 'Tunggu perubahan layar',
  ask_clarification: 'Perlu penjelasan', done: 'Tugas selesai', fail: 'Tugas terhenti',
};
export function actionLabel(name?:string, args?:unknown) {
  const a = (args && typeof args === 'object' ? args : {}) as Record<string,unknown>;
  if(name==='open_app' && typeof a.name==='string' && !/[\\/]/.test(a.name)) return 'Buka '+a.name.slice(0,48);
  if(name==='scroll' && a.direction==='down') return 'Gulir ke bawah';
  if(name==='scroll' && a.direction==='up') return 'Gulir ke atas';
  if(name==='press' && Array.isArray(a.keys)) return 'Tekan '+a.keys.join(' + ').toUpperCase().slice(0,32);
  return actions[name || ''] || 'Jalankan tindakan';
}

export function activity(e: LiveEvent, seq:number): OverlayDebugEntry | null {
  const createdAt=Date.now();
  const id=e.sessionId+'-'+(e.callId || 'row-'+seq);
  const text=(e.text || e.delta || '').trim();
  if(e.type==='input_text'||e.type==='input_transcript'||e.type==='output_text'){
    if(!text || (e.type!=='input_text' && e.final!==true) || text.startsWith('[THINK]'))return null;
    const reply=e.type==='output_text';
    return {id:'text-'+seq,createdAt,kind:reply?'reply':'user',title:text.replace(/^\[HEARD\]\s*/,''),status:reply?'Dive':'Kamu'};
  }
  if(e.type==='error')return {id,createdAt,kind:'error',title:'Sesi mengalami kendala. Periksa riwayat.',status:'Kendala'};
  if(e.type!=='tool_call' && e.type!=='tool_result')return null;
  const title=actionLabel(e.name,e.arguments);
  if(e.type==='tool_call')return {id,createdAt,title,kind:'tool',status:'Proses'};
  const cancelled=e.status==='cancelled';
  const failed=e.ok===false || ['failed','rejected','error'].includes(e.status||'');
  const check=e.status==='unverified'||['uncertain','contradicted'].includes(e.verdict?.kind||'');
  const detail=cancelled?'Tindakan dihentikan.': check?'Hasil belum bisa dipastikan.':
    failed?(/stale/.test(e.error||'')?'Tampilan sudah berubah.':/cannot find the file/i.test(e.error||'')?'Aplikasi tidak ditemukan.':'Tindakan belum berhasil.'):undefined;
  return {id,createdAt,title,detail,kind:failed?'error':check?'tool':'result',status:cancelled?'Batal':failed?'Gagal':check?'Periksa':e.verdict?.kind==='confirmed'?'Berhasil':'Selesai'};
}

export function addActivity(rows:OverlayDebugEntry[], next:OverlayDebugEntry) {
  const old=rows.find(r=>r.id===next.id);
  if(old?.kind==='tool')next={...next,title:old.title};
  const last=rows.at(-1);
  if(last && last.kind===next.kind && next.kind==='user' && next.createdAt-last.createdAt<1500 && next.title===last.title) return rows;
  return [...rows.filter(r=>r.id!==next.id),next].slice(-5);
}
