const $ = id => document.getElementById(id);
const text = (id,v) => $(id).textContent = v;
const fmt = n => n == null ? '—' : n.toLocaleString('en-US');
const date = (t,short=false) => new Date(t*1000).toLocaleString('en-GB',{
  timeZone:'Asia/Kolkata',day:'numeric',month:'short',hour:'2-digit',minute:'2-digit',
  second:short?undefined:'2-digit',hourCycle:'h23'});
const mib = bytes => bytes/1048576;
const size = bytes => bytes>=2**30 ? (bytes/2**30).toFixed(2)+' GiB' : mib(bytes).toFixed(1)+' MiB';
const span = t => [Math.floor(t/3600), Math.floor(t/60)%60,Math.floor(t)%60].map(n=>String(n).padStart(2,'0')).join(':');
let data, online=false, received=0;
const tip=document.createElement('div');
tip.id='tip';tip.hidden=true;document.body.append(tip);

// Decorative strands echo the thread in the Sutra mark.
const threads=document.querySelector('.threads');
for(let i=0;i<34;i++){
  const path=document.createElementNS(threads.namespaceURI,'path');
  path.setAttribute('d',`M0 ${75+i} C160 ${-80+i*6} 200 ${240-i*4} 350 ${82-i}
    S515 ${-20+i*6} 700 ${106-i*2}`);
  path.setAttribute('stroke',i%11===0?'#ffbf5b':`hsl(${245+i},96%,75%)`);
  threads.append(path);
}

function metrics(id,items){
  $(id).replaceChildren(...items.map(([name,value])=>{
    const div=document.createElement('div');div.className='metric';
    for(const [tag,txt] of [['label',name],['strong',value]]){
      const node=document.createElement(tag);node.textContent=txt;div.append(node);
    }
    return div;
  }));
}

function rows(id,items){
  $(id).replaceChildren(...items.map(([cls,...cells])=>{
    const tr=document.createElement('tr');tr.className=cls;
    for(const v of cells){const td=document.createElement('td');td.textContent=v;tr.append(td)}
    return tr;
  }));
}

function timeline(s){
  const planned=s.duration===1800 ? [[180,'worker-a'],[360,'sutra-2'],[600,'primary'],[1200,'worker-b'],[1440,'sutra-3']] :
    [1,6,12,18,24,30,36,42,47].map((h,i)=>[h*3600,['worker-a','sutra-2','worker-b','sutra-3','primary','worker-a','sutra-1','worker-b','sutra-2'][i]]);
  // Some early trials had a different order. Match each actual interruption only once.
  const list=[],pending={};
  for(const e of s.events){
    const id=e.service||'primary';
    if(e.event==='interrupt'){
      const idx=planned.findIndex(([t,k])=>k===id && Math.abs(t-e.elapsed)<180);
      if(idx!==-1)planned.splice(idx,1);
      pending[id]=e.elapsed;
      list.push(['',date(s.start+e.elapsed),id,'Interrupted','—']);
    } else if(e.event==='restarted'||e.event==='promoted'||e.event==='new_work_completed'){
      const label={restarted:'Restarted',promoted:'Standby promoted',new_work_completed:'New work completed'}[e.event];
      list.push(['',date(s.start+e.elapsed),id,label,(e.seconds??e.elapsed-pending[id]).toFixed(3)+' s']);
    }
  }
  if(!s.final)for(const [t,id] of planned)list.push(['future',date(s.start+t),id,id==='primary'?'Planned promotion':'Planned crash',s.lastEvent>s.start+t+180?'Unconfirmed':'Scheduled']);
  rows('faults',list);
}

function graph(title,subtitle,points,unit,colors,names,cut,finish,digits){
  const a=document.createElement('article');
  a.innerHTML='<span></span><label></label><strong></strong><canvas role="img"></canvas>';
  $('plots').append(a);
  const c=a.querySelector('canvas'),ctx=c.getContext('2d');
  const last=points.at(-1),p=points.filter(row=>row[0]>=cut);
  const display=row=>colors.map((_,i)=>(names[i]?names[i]+' ':'')+row[i+1].toFixed(digits)+unit).join('  ·  ');
  a.querySelector('label').textContent=title;
  a.querySelector('span').textContent=subtitle;
  const value=a.querySelector('strong');
  if(!last)value.textContent='No samples';
  else colors.forEach((color,i)=>{
    const item=document.createElement('span');
    item.style.setProperty('--series',color);
    item.textContent=(names[i]?names[i]+' ':'')+last[i+1].toFixed(digits)+unit;
    value.append(item);
  });
  c.setAttribute('aria-label',title+' — '+(last?display(last):'Unavailable'));
  const w=c.clientWidth,h=c.clientHeight,dpr=window.devicePixelRatio||1;
  c.style.minWidth='0';c.width=w*dpr;c.height=h*dpr;ctx.scale(dpr,dpr);
  ctx.font='11px system-ui';ctx.fillStyle='#a2aac1';
  if(!p.length){ctx.fillText('No measurements in this range',12,65);return}
  const vals=p.flatMap(v=>v.slice(1));
  let low=Math.min(...vals), high=Math.max(...vals);
  const pad=Math.max((high-low)*.14,10**(-digits),high*.018);
  low=Math.max(0,low-pad);high+=pad;
  const left=49,right=w-9,bottom=h-26;
  const x=t=>left+(right-left)*(t-cut)/Math.max(1,finish-cut);
  const y=v=>bottom-(bottom-12)*(v-low)/(high-low);
  function line(x1,y1,x2,y2,color){
    ctx.strokeStyle=color;ctx.lineWidth=1;ctx.beginPath();ctx.moveTo(x1,y1);ctx.lineTo(x2,y2);ctx.stroke();
  }
  for(let i=0;i<=3;i++){
    const v=low+(high-low)*i/3;
    ctx.textAlign='right';ctx.fillText(v.toFixed(Math.max(0,Math.ceil(Math.log10(3/(high-low))))),left-6,y(v)+4);
    line(left,y(v),right,y(v),'#2b3041');
  }
  const intervals=w<420?2:4;
  for(let i=0;i<=intervals;i++){
    const t=cut+(finish-cut)*i/intervals;
    ctx.textAlign=i===0?'left':i===intervals?'right':'center';
    ctx.fillText(span(t).slice(0,5),x(t),h-6);
  }
  for(const e of data.events)if(e.event==='interrupt'&&e.elapsed>=cut)line(x(e.elapsed),12,x(e.elapsed),bottom,'#ff9954');
  colors.forEach((color,i)=>{
    const fill=ctx.createLinearGradient(0,12,0,bottom);
    fill.addColorStop(0,color+'40');fill.addColorStop(1,color+'00');
    ctx.strokeStyle=color;ctx.lineWidth=1.7;ctx.lineJoin='round';
    let start;
    function drawSegment(end){
      ctx.stroke();
      ctx.lineTo(end,bottom);ctx.lineTo(start,bottom);ctx.closePath();
      ctx.fillStyle=fill;ctx.fill();
    }
    for(const [j,v] of p.entries()){
      if(j===0||v[0]-p[j-1][0]>(title==='Container CPU'||title==='Container memory'?650:175)){
        if(j)drawSegment(x(p[j-1][0]));
        start=x(v[0]);ctx.beginPath();ctx.moveTo(start,y(v[i+1]));
      }
      else ctx.lineTo(x(v[0]),y(v[i+1]));
    }
    drawSegment(x(last[0]));ctx.fillStyle=color;ctx.beginPath();ctx.arc(x(last[0]),y(last[i+1]),3.2,0,Math.PI*2);ctx.fill();
  });
  c.onpointermove=e=>{
    const near=p.reduce((r,v)=>Math.abs(x(v[0])-e.offsetX)<Math.abs(x(r[0])-e.offsetX)?v:r);
    tip.textContent=date(data.start+near[0])+' IST\n'+display(near);tip.hidden=false;
    tip.style.left=Math.max(4,Math.min(innerWidth-tip.offsetWidth-6,e.clientX+10))+'px';
    tip.style.top=Math.max(4,e.clientY-tip.offsetHeight-10)+'px';
  };
  c.onpointerleave=()=>tip.hidden=true;
}

function plots(){
  if(!data)return;
  tip.hidden=true;
  const s=data, end=Math.max(1,s.lastEvent-s.start,s.latency.at(-1)?.[0]||0,s.resources.at(-1)?.t||0);
  const cut=Math.max(0,end-(Number($('range').value)||end));
  $('plots').replaceChildren();
  const purple='#ac91ff',green='#48e3bf';
  graph('Completion rate','Workflows per second',s.samples.filter(v=>v[5]!=null).map(v=>[v[0],v[5]]),' /s',[purple],[],cut,end,2);
  graph('Start latency','Per minute · includes retries',s.latency.map(v=>v.slice(0,3)),' ms',[green,'#ffbd61'],['p50','p99'],cut,end,0);
  graph('Container CPU','All services combined',s.resources.map(r=>[r.t,r.cpu]),' cores',['#64c6ff'],[],cut,end,2);
  graph('Container memory','All services combined',s.resources.map(r=>[r.t,r.mem]),' MiB',['#ef94cf'],[],cut,end,1);
  graph('Database size','Active PostgreSQL database',s.samples.map(r=>[r[0],mib(r[4])]),' MiB',[green],[],cut,end,1);
}

function clock(){
  if(!data)return;
  const s=data,now=s.now+(Date.now()-received)/1000,stale=!online||(!s.final&&now-s.lastEvent>150);
  const elapsed=Math.max(0,(!s.final&&!stale?now:s.lastEvent)-s.start);
  text('time',span(elapsed)+' elapsed');
  const status=s.final?.event|| (stale?'stale':elapsed>=s.duration?'auditing':'live');
  text('status',status[0].toUpperCase()+status.slice(1));
  $('status').className=['live','passed','auditing'].includes(status)?'':'warn';
  text('alert',!online?'Dashboard disconnected. Showing the last snapshot.':stale?'No recent monitor events. Check the test supervisor.':s.invalid?'Some log records were unreadable. Check the original files.':s.unknown?'Some starts have unknown outcomes. Check the audit.':s.final?.event==='error'?'Monitor error. Check errors.log in the run directory.':'');
}

function render(s){
  const last=s.samples.at(-1),done=s.audit?.completed??last[1],pct=100*done/s.target;
  text('title',s.duration===1800?'30-minute trial':'48-hour endurance test');
  text('stamp','Last sample '+date(s.start+last[0])+' IST');
  text('completed',fmt(done));text('target','/ '+fmt(s.target));
  text('endLabel',s.final?'Ended':'Scheduled end');text('end',date(s.final?s.lastEvent:s.start+s.duration,true)+' IST');
  $('bar').style.width=Math.min(100,pct)+'%';text('percent',pct.toFixed(2)+'% complete');
  metrics('totals',s.audit?[['Run ID mismatches',fmt(s.audit.mismatches)],['Completed steps',fmt(s.audit.steps)],['Extra attempts',fmt(s.audit.retries)],['Start p99',s.p99+' ms']]:
    [['Sampled workflows',fmt(last[1]+last[2]+last[3])],['In progress',fmt(last[2])],['Other states',fmt(last[3])],['Unknown starts',fmt(s.unknown)]]);
  const r=s.replication,m=s.resources.at(-1),available=r.at&&r.state!=='unavailable';
  text('probe',s.final?'Test ended · last recorded role':r.at?'Checked '+date(r.at)+' IST':'Live check disabled');
  metrics('db',[['Write target',s.promoted?'Promoted standby':'Original primary'],['Replication',available?r.state==='none'?'No replica':r.state:'Unverified'],['Mode',available&&r.sync!=='none'?r.sync:'—'],['Replay lag',available&&r.lag>=0?fmt(r.lag)+' B':'—']]);
  text('summary',m?'Container samples · '+date(s.start+m.t)+' IST':'No container samples');
  rows('services',(m?.containers||[]).map(([name,cpu,mem])=>['',name,cpu.toFixed(3),mem.toFixed(1)]));
  text('footer','Revision '+s.revision+' · '+date(s.start)+' IST start · Elapsed time on charts (hh:mm) · Orange lines mark interruptions. Workflow counts are sampled separately from client starts. The final audit checks every run ID.');
  timeline(s);plots();clock();
}

async function update(){
  try{
    const res=await fetch('/data',{cache:'no-store'});
    if(!res.ok)throw Error();
    data=await res.json();received=Date.now();online=true;render(data);
  }catch{
    online=false;
    if(!data)text('alert','Waiting for readable test logs. Retrying in 10 seconds.');
    else clock();
  }
  if(!data?.final)setTimeout(update,10000);
}
$('range').onchange=plots;
window.addEventListener('resize',plots);setInterval(clock,1000);update();
