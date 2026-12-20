import { CODES } from './snippets.js'
import { IMAGES } from './images.js'

function toast(text){const el=document.querySelector('.toast');el.textContent=text;el.hidden=false;clearTimeout(toast.timer);toast.timer=setTimeout(()=>el.hidden=true,2200)}
async function copy(text){try{await navigator.clipboard.writeText(text);toast('已复制')}catch{const t=document.createElement('textarea');t.value=text;t.style.position='fixed';t.style.left='-9999px';document.body.append(t);t.select();const ok=document.execCommand('copy');t.remove();toast(ok?'已复制':'复制失败，请手动选择代码复制')}}
document.querySelectorAll('[data-copy]').forEach(el=>el.addEventListener('click',()=>copy(el.dataset.copy)));
document.querySelectorAll('[data-code]').forEach(el=>{const box=document.createElement('div');box.className='codebox';const bar=document.createElement('div');bar.className='codebar';const label=document.createElement('span');label.textContent=el.dataset.label;const b=document.createElement('button');b.textContent='复制代码';const pre=document.createElement('pre');const code=document.createElement('code');code.textContent=CODES[el.dataset.code];b.addEventListener('click',()=>copy(code.textContent));bar.append(label,b);pre.append(code);box.append(bar,pre);el.append(box)});
document.getElementById('model').addEventListener('change',e=>{for(const id of ['codex-api','codex-legacy'])document.querySelector(`[data-code="${id}"] code`).textContent=CODES[id].replace('gpt-6-astra',e.target.value)});
document.querySelectorAll('.tabs').forEach(tabs=>{const buttons=[...tabs.querySelectorAll('.tab')];function select(b){buttons.forEach(x=>{x.setAttribute('aria-selected',x===b);document.getElementById(x.dataset.tab).hidden=x!==b});updateToc(active)}buttons.forEach((b,i)=>{b.id='tab-'+b.dataset.tab;b.setAttribute('aria-controls',b.dataset.tab);document.getElementById(b.dataset.tab).setAttribute('role','tabpanel');document.getElementById(b.dataset.tab).setAttribute('aria-labelledby',b.id);b.addEventListener('click',()=>select(b));b.addEventListener('keydown',e=>{if(e.key==='ArrowRight'||e.key==='ArrowLeft'){e.preventDefault();const n=buttons[(i+(e.key==='ArrowRight'?1:buttons.length-1))%buttons.length];n.focus();select(n)}})})});
const dialog=document.querySelector('.lightbox');dialog.querySelector('button').onclick=()=>dialog.close();dialog.addEventListener('click',e=>{if(e.target===dialog)dialog.close()});
document.querySelectorAll('[data-gallery]').forEach(host=>{const ids=host.dataset.gallery.split(',');const captions=host.dataset.captions.split('|');const detail=document.createElement('details');detail.className='gallery';detail.innerHTML='<summary>查看步骤截图<span>'+ids.length+' 张 · 点击展开</span></summary><div class="gallery-body"><button class="gallery-image" aria-label="放大当前截图"><img loading="lazy" alt=""></button><div class="gallery-controls"><p></p><span class="count"></span><button class="prev" aria-label="上一张截图">←</button><button class="next" aria-label="下一张截图">→</button></div></div>';let i=0;const img=detail.querySelector('img');function update(){const asset=IMAGES[ids[i]];img.src=asset.src;img.width=asset.width;img.height=asset.height;img.alt=captions[i];detail.querySelector('p').textContent=captions[i];detail.querySelector('.count').textContent=(i+1)+' / '+ids.length;detail.querySelector('.prev').disabled=i===0;detail.querySelector('.next').disabled=i===ids.length-1}detail.addEventListener('toggle',()=>{detail.querySelector('summary span').textContent=ids.length+' 张 · 点击'+(detail.open?'收起':'展开');if(detail.open)update()});detail.querySelector('.prev').onclick=()=>{if(i>0){i--;update()}};detail.querySelector('.next').onclick=()=>{if(i<ids.length-1){i++;update()}};detail.querySelector('.gallery-image').onclick=()=>{dialog.querySelector('img').src=img.src;dialog.querySelector('img').alt=img.alt;dialog.showModal()};host.append(detail)});
document.getElementById('support-qr').loading='lazy';
document.getElementById('support-qr').src=IMAGES['1'].src;
const pages=[...document.querySelectorAll('.page')],navs=[...document.querySelectorAll('.nav-link')];let active=pages[0];
function updateToc(page) {
  const toc = document.getElementById('toc')
  toc.replaceChildren()
  page.querySelectorAll('h2[id],h3[id]').forEach(heading => {
    if (heading.closest('[hidden],details:not([open])')) return
    const link = document.createElement('a')
    link.href = '#' + heading.id
    link.textContent = heading.textContent
    toc.append(link)
  })
}
document.getElementById('codex-manual').addEventListener('toggle', () => updateToc(active))
function closeMenu(){document.querySelector('.sidebar').classList.remove('open');document.querySelector('.scrim').classList.remove('show');document.querySelector('.menu').setAttribute('aria-expanded','false')}
const legacyAnchors={'quick-start':'start','account':'start','recharge':'start','api-key':'start','first-request':'api-responses','domains':'overview','speed-script':'faq','goal-workflow':'codex','svip':'usage','error-codes':'faq','security':'faq','version':'overview'};
function hashId(){try{const id=decodeURIComponent(location.hash.slice(1))||'overview';return legacyAnchors[id]||id}catch{return 'overview'}}
function revealTarget(){const target=document.getElementById(hashId());if(!target)return;const panel=target.closest('.tab-panel');if(panel?.hidden){document.querySelector('[data-tab="'+panel.id+'"]')?.click()}for(let parent=target;parent;parent=parent.parentElement){if(parent.tagName==='DETAILS')parent.open=true}}
function route(){revealTarget();const hash=hashId();const target=document.getElementById(hash);const page=target?.closest('.page')||pages[0];if(page!==active){active.querySelectorAll('details[open]').forEach(x=>{if(x.classList.contains('gallery'))x.open=false});}pages.forEach(p=>p.classList.toggle('active',p===page));active=page;navs.forEach(a=>{const yes=a.hash==='#'+page.id;a.classList.toggle('active',yes);if(yes)a.setAttribute('aria-current','page');else a.removeAttribute('aria-current')});document.getElementById('crumb').textContent=page.dataset.title;document.title=page.dataset.title+' · AIFXO 使用教程';updateToc(page);const next=pages[(pages.indexOf(page)+1)%pages.length];document.getElementById('next-page').textContent='下一节：'+next.dataset.title+' →';document.getElementById('next-page').onclick=()=>location.hash=next.id;closeMenu();if(target&&target!==page){requestAnimationFrame(()=>{target.scrollIntoView();window.scrollBy(0,-100)})}else window.scrollTo(0,0)}
document.querySelector('.skip-link').addEventListener('click',e=>{e.preventDefault();document.getElementById('main').focus({preventScroll:true});window.scrollTo(0,0)});
window.addEventListener('hashchange',route);route();document.querySelector('.menu').onclick=()=>{const open=document.querySelector('.sidebar').classList.toggle('open');document.querySelector('.scrim').classList.toggle('show',open);document.querySelector('.menu').setAttribute('aria-expanded',String(open))};document.querySelector('.scrim').onclick=closeMenu;
const search=document.getElementById('search'),results=document.getElementById('search-results');
const index=pages.map(p=>({id:p.id,title:p.dataset.title,description:p.dataset.description,text:(p.dataset.title+' '+p.dataset.description+' '+p.textContent).toLowerCase(),panels:[...p.querySelectorAll('.tab-panel')].map(panel=>({id:panel.id,title:document.getElementById('tab-'+panel.id).textContent,text:panel.textContent.toLowerCase()}))}));
function searchMatches(q){
 const words=q.split(/\s+/),includes=text=>words.every(word=>text.toLowerCase().includes(word));
 const rank=title=>title.toLowerCase()===q?100:includes(title)?40:0;
 return index.filter(p=>includes(p.text)).map(p=>{
  const panel=p.panels.filter(x=>includes(x.title+' '+x.text)).sort((a,b)=>rank(b.title)-rank(a.title))[0];
  const target=panel&&p.title.toLowerCase()!==q?panel:null;
  return {...p,id:target?.id||p.id,title:p.title+(target?' · '+target.title:''),score:Math.max(rank(p.title),target?rank(target.title):0)+(includes(p.description)?10:0)};
 }).sort((a,b)=>b.score-a.score).slice(0,7);
}
search.addEventListener('input',()=>{const q=search.value.trim().toLowerCase();results.replaceChildren();results.hidden=!q;if(!q)return;const matches=searchMatches(q);if(!matches.length){const empty=document.createElement('div');empty.className='empty';empty.textContent='没有找到相关内容，换个关键词试试。';results.append(empty)}for(const p of matches){const b=document.createElement('button');const strong=document.createElement('strong'),small=document.createElement('small');strong.textContent=p.title;small.textContent=p.description;b.append(strong,small);b.onclick=()=>{if(hashId()===p.id)route();else location.hash=p.id;results.hidden=true;search.value='';search.blur()};results.append(b)}});search.addEventListener('keydown',e=>{if(e.key==='Enter')results.querySelector('button')?.click();if(e.key==='Escape'){results.hidden=true;search.blur()}});document.addEventListener('click',e=>{if(!e.target.closest('.search-wrap'))results.hidden=true});document.addEventListener('keydown',e=>{if(e.key==='/'&&!['INPUT','TEXTAREA','SELECT'].includes(document.activeElement.tagName)){e.preventDefault();search.focus()}if(e.key==='Escape')closeMenu()});

function notifyParent(){if(window.parent!==window)window.parent.postMessage({type:'aifxo-guide-route',hash:location.hash,title:document.title},location.origin)}
window.addEventListener('hashchange',notifyParent);
window.addEventListener('message',event=>{if(event.source!==window.parent||event.origin!==location.origin||event.data?.type!=='aifxo-guide-navigate')return;const hash=event.data.hash;if(typeof hash==='string'&&/^#[a-z0-9-]*$/.test(hash)&&location.hash!==hash)location.hash=hash});
notifyParent();
