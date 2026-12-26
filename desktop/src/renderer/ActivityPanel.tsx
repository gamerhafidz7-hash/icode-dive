import { useLayoutEffect, useRef, useState } from 'react';
import type { OverlayDebugEntry } from '../shared/overlay';

const key='dive.activity.position';
function loadPoint(){
  try {
    const p=JSON.parse(localStorage.getItem(key)||'null');
    if(Number.isFinite(p?.x)&&Number.isFinite(p?.y)) return {x:Number(p.x),y:Number(p.y)};
  } catch {}
  return null;
}

export default function ActivityPanel({entries}:{entries:OverlayDebugEntry[]}) {
  const panel=useRef<HTMLElement>(null);
  const header=useRef<HTMLDivElement>(null);
  const drag=useRef<{x:number;y:number}|null>(null);
  const [point,setPoint]=useState(loadPoint);
  const [small,setSmall]=useState(false);
  useLayoutEffect(()=>{
    const el=panel.current!;
    let active=false;
    const track=(e:MouseEvent)=>{
      const r=header.current!.getBoundingClientRect();
      const inside=!!drag.current || (e.clientX>=r.left && e.clientX<=r.right && e.clientY>=r.top && e.clientY<=r.bottom);
      if(inside!==active){active=inside;window.overlay.setHudMouse(active)}
    };
    const fit=()=>setPoint(p=>{
      if(!p)return null;
      const x=Math.max(8,Math.min(p.x,window.innerWidth-el.offsetWidth-8));
      const y=Math.max(8,Math.min(p.y,window.innerHeight-el.offsetHeight-8));
      return x===p.x && y===p.y?p:{x,y};
    });
    const resize=new ResizeObserver(fit);
    resize.observe(el);
    window.addEventListener('resize',fit);
    window.addEventListener('mousemove',track);
    return ()=>{resize.disconnect();window.removeEventListener('resize',fit);window.removeEventListener('mousemove',track);window.overlay.setHudMouse(false)};
  },[]);
  return <aside ref={panel} className="debug-hud" style={point?{left:point.x,top:point.y,right:'auto'}:undefined}>
    <div className="debug-hud-header" ref={header}
      onPointerDown={e=>{
        if(e.button!==0 || (e.target as Element).closest('button'))return;
        const r=panel.current!.getBoundingClientRect();
        drag.current={x:e.clientX-r.left,y:e.clientY-r.top};
        e.currentTarget.setPointerCapture(e.pointerId);
      }}
      onPointerMove={e=>{
        const d=drag.current, el=panel.current;
        if(!d||!el)return;
        setPoint({x:Math.max(8,Math.min(e.clientX-d.x,innerWidth-el.offsetWidth-8)),y:Math.max(8,Math.min(e.clientY-d.y,innerHeight-el.offsetHeight-8))});
      }}
      onLostPointerCapture={()=>{
        drag.current=null;
        if(point)localStorage.setItem(key,JSON.stringify(point));
      }}>
      <span className="grip">⠿</span> Aktivitas Dive
      <button type="button" onClick={()=>setSmall(v=>!v)}>{small?'Perluas':'Ringkas'}</button>
    </div>
    <div className="debug-hud-list">
      {entries.slice(small?-1:-5).reverse().map(entry=>(
        <div key={entry.id} className={'debug-hud-item kind-'+entry.kind}>
          <div className="debug-hud-row">
            <span className="debug-hud-tag">{entry.status}</span>
            <span className="debug-hud-title">{entry.title}</span>
          </div>
          {entry.detail && <div className="debug-hud-detail">{entry.detail}</div>}
        </div>
      ))}
    </div>
  </aside>;
}
