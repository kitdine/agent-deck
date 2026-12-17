import { useEffect, useLayoutEffect, useRef, useState } from 'react';
import { CaretDown, CaretLeft, CaretUp, ChatCircleDots, Check, Copy, Info, SpinnerGap, Warning } from '@phosphor-icons/react';
import './auxiliarySessions.css';
import { meta, quotaMeta, sessionsOf } from './data.js';
import { catalogs } from './i18n.js';
import { spanText } from './span.js';
import { syntheticSnapshotTime, formatSnapshotTime } from './auxiliaryMenuTime.js';
import { ClientGlyph } from './ClientGlyph.jsx';
import { MiddleText } from './Breakdown.jsx';
import { Hint } from './Hint.jsx';
import { projectKey, projectLabel, projectRows } from './sessionProjects.js';
import { SESSION_CASES, sessionCase } from './sessionCases.js';
export const AUX_MENUBAR_STATES = ['everyday','normal','empty','unknown','partial','stale','loading','failed','unavailable','override','legacy','defaultUnknown','sourceUnavailable','inputMismatch',...SESSION_CASES];
const SHOWN = 6;
const EDGE = 10;
const fixtures = [
  {id:'task-01',client:'codex',project:'demo',model:'gpt-5.6-sol',ago:12,kind:'work',minutes:30,days:0,calls:4,reason:'origin_metadata_missing',override:true,automatic:'unknown',revision:2},
  {id:'child-1',client:'codex',project:'demo',model:'gpt-5.6-sol',ago:48,kind:'unknown',minutes:15,days:0,calls:2,reason:'task_child_unconfirmed'},
  {id:'old-01',client:'claude',project:'research',model:'claude-opus-5',ago:95,kind:'unknown',minutes:null,days:0,calls:null,reason:'origin_metadata_missing'},
  {id:'maint-1',client:'claude',project:'demo',model:'claude-opus-5',ago:130,kind:'auxiliary',minutes:10,days:0,calls:3,reason:'maintenance_origin'},
  {id:'task-02',client:'claude',project:'research',model:'claude-opus-5',ago:2*1440,kind:'unknown',minutes:20,days:2,calls:2,reason:'origin_metadata_missing'},
  {id:'maint-2',client:'codex',project:'archive',model:'codex-auto-review',ago:15*1440,kind:'auxiliary',minutes:5,days:15,calls:1,reason:'maintenance_origin'},
];
// 日常标本与面板总览是同一批会话：全部范围的会话数与项目数等于主金额旁的两个数。
function everyday(client, period) {
  return sessionsOf(client, period).map(item => ({
    id:item.sessionId,client:item.client,project:item.project,title:item.title,model:item.model,kind:item.kind,minutes:item.minutes,days:0,
    ago:Math.round(quotaMeta.now/60-item.lastAt.getTime()/60e3),reason:item.kind==='auxiliary'?'maintenance_origin':'default_work',
  }));
}
// 出图用：读取中、失败、旧数据也用日常那批会话，与主金额旁的数对得上。
const fullRows=()=>new URLSearchParams(window.location.search).get('auxData')==='everyday';
export function auxiliarySelection(client, period, scope, state) {
  const days = {today:1,'7d':7,'30d':30}[period];
  let data=(sessionCase(state)??(state==='everyday'||fullRows()?everyday(client,period):fixtures)).map(x=>({automatic:x.kind,override:false,revision:0,...x}));
  data=data.map(x=>state==='unknown'?{...x,kind:'unknown',automatic:'unknown',override:false,reason:'origin_metadata_missing'}:state==='override'&&x.id==='old-01'?{...x,kind:'work',override:true,revision:3}:x);
  if(['sourceUnavailable','inputMismatch'].includes(state))data=data.map(x=>({...x,kind:x.override?x.kind:'unknown',automatic:'unknown',reason:state==='sourceUnavailable'?'origin_source_unavailable':'origin_input_mismatch'}));
  if(state==='empty') data=[];
  return data.filter(x=>(client==='all'||client===x.client)&&x.days<days&&(scope==='all'||(scope==='work'?x.kind!=='auxiliary':x.kind==='auxiliary')));
}
// 条件标本替换整份会话时，主金额旁的会话数与项目数也从它算。
export function sessionCaseTotals(client,period,state){
  if(!SESSION_CASES.includes(state))return null;
  const all=auxiliarySelection(client,period,'all',state);
  return {sessions:all.length,projects:projectRows(all).total};
}
export function auxiliaryMenuView(client,period,scope,state){
  if(['legacy','defaultUnknown'].includes(state))return null;
  const recent=auxiliarySelection(client,period,scope,state);
  const known=recent.filter(x=>x.minutes!==null);
  const grouped=projectRows(recent);
  return {available:state!=='unavailable',selection:{client,period,scope},publication_id:`fixture-${state}-${client}-${period}-${scope}`,generated_at:syntheticSnapshotTime(meta.today),
    origin_coverage:{complete:!['partial','sourceUnavailable','inputMismatch'].includes(state),unknown_count:state==='partial'?null:recent.filter(x=>x.kind==='unknown').length},
    counts:{sessions:recent.length,projects:grouped.total,known_duration_ms:recent.length&&known.length===0?null:known.reduce((n,x)=>n+x.minutes*60000,0),missing_duration_count:recent.length-known.length},recent,projects:grouped.projects,more_projects:grouped.more,
    work_signals:{activity:{available:false},workflow:{available:false},tooling:{available:false}}};
}
export function originInspectCommand(item){
  const quote=value=>"'"+String(value).replace(/'/g,"'\\''")+"'";
  return `agentdeck session classify --id ${quote(item.id)} --client ${quote(item.client)}`;
}
function agoText(minutes,lang){
  const formatter=new Intl.RelativeTimeFormat(catalogs[lang].locale,{numeric:'auto'});
  if(minutes<1)return lang==='zh'?'刚刚':'now';
  if(minutes<60)return formatter.format(-minutes,'minute');
  if(minutes<1440)return formatter.format(-Math.round(minutes/60),'hour');
  return formatter.format(-Math.round(minutes/1440),'day');
}
const durationText=(minutes,missing,count)=>missing===count?'—':`${missing>0?'≈':''}${spanText(minutes)}`;
// 文字放不下时为真，悬停给全文。
function useClipped(text){
  const node=useRef(null);const [clipped,setClipped]=useState(false);
  useLayoutEffect(()=>{setClipped(node.current.scrollWidth>node.current.clientWidth+1);},[text]);
  return [node,clipped];
}
function ProjectRow({row,index,lang}){
  const t=(a,b)=>lang==='zh'?a:b;
  const name=projectLabel(row.key,lang);
  const [text,clipped]=useClipped(name);
  const lines=[clipped?name:null,row.missing>0?t(`${row.missing} 个会话没有时长记录，未计入`,row.missing===1?'1 session has no recorded duration and is not counted':`${row.missing} sessions have no recorded duration and are not counted`):null].filter(Boolean);
  return <Hint as="div" id={`project-${index}`} className="asc-project" role="group" label={name} lines={lines}>
    <b ref={text}>{name}</b>
    <span>{t(`${row.sessions} 会话`,`${row.sessions} ${row.sessions===1?'session':'sessions'}`)}</span>
    <strong className={row.missing===row.sessions?'is-unknown':undefined}>{durationText(row.minutes,row.missing,row.sessions)}</strong>
  </Hint>;
}
// 按项目：先列 6 个，其余可展开；超过 12 个的只给数量。
function ProjectList({view,lang}){
  const t=(a,b)=>lang==='zh'?a:b;
  const params=new URLSearchParams(window.location.search);
  const [open,setOpen]=useState(params.get('projects')==='1');
  const rows=open?view.projects:view.projects.slice(0,SHOWN);
  const rest=view.projects.length-SHOWN+view.more_projects;
  return <div className="card asc-projects" data-asc-projects>
    <div className="card-head"><span>{t('按项目','By project')}</span></div>
    {rows.map((row,index)=><ProjectRow key={row.key} row={row} index={index} lang={lang}/>)}
    {open&&view.more_projects>0&&<p className="asc-rest">{t(`还有 ${view.more_projects} 个项目`,view.more_projects===1?'1 more project':`${view.more_projects} more projects`)}</p>}
    {view.projects.length>SHOWN&&<button type="button" className="bd-more" aria-expanded={open} onClick={()=>setOpen(!open)}>{open?t('收起','Show less'):t(`另有 ${rest} 项`,`and ${rest} more`)}{open?<CaretUp size={11}/>:<CaretDown size={11}/>}</button>}
  </div>;
}
// 最近一行：有标题时标题在前、项目移到第二行；标题放不下时悬停给全文。
function SessionRow({item,index,lang,tag,onOpen,onMenu}){
  const project=projectLabel(projectKey(item),lang);
  const name=item.title||project;
  const [text,clipped]=useClipped(name);
  const second=[item.title&&item.project?project:null,item.model].filter(Boolean).join(' · ')||'—';
  const duration=item.minutes===null?'—':spanText(item.minutes);
  return <Hint as="button" type="button" id={`session-${index}`} className="asc-row" data-asc-id={item.id} lines={clipped?[name]:[]} aria-label={[name,tag,duration,catalogs[lang].clients[item.client],second,agoText(item.ago,lang)].filter(Boolean).join(', ')} onClick={onOpen} onContextMenu={onMenu}>
    <span className="asc-line"><span className="asc-title"><b ref={text}>{name}</b>{tag&&<span className="asc-tag">{tag}</span>}</span><strong className={item.minutes===null?'is-unknown':undefined}>{duration}</strong></span>
    <span className="asc-line"><span className="asc-meta"><ClientGlyph client={item.client} lang={lang}/><span>{second}</span></span><span className="asc-when">{agoText(item.ago,lang)}</span></span>
  </Hint>;
}
// 会话详情：标题、归属、四行事实。分类怎么来的只在「分类」行的悬停里。
function SessionDetail({item,lang,labels,reason,rule,copied,onCopy}){
  const t=(a,b)=>lang==='zh'?a:b;
  const project=projectLabel(projectKey(item),lang);
  const origin=[[t('自动分类','Automatic'),labels[item.automatic]],[t('原因','Reason'),reason],[t('规则版本','Rule version'),rule],[t('覆盖版本','Override revision'),item.revision]].map(pair=>pair.join(t('：',': ')));
  const result=kind=>copied===null||copied.kind!==kind?null:copied.ok?t('已复制','Copied'):t('复制失败','Copy failed');
  const lastAt=new Date(quotaMeta.now*1000-item.ago*60e3);
  return <div className="asc-detail">
    <h3>{item.title||project}</h3>
    <p>{[catalogs[lang].clients[item.client],item.title?project:null,item.model].filter(Boolean).join(' · ')}</p>
    <dl>
      <Hint as="div" id="origin" label={t('分类','Category')} lines={origin}><dt>{t('分类','Category')}</dt><dd>{labels[item.kind]}{item.override&&<small>{t('已修正','Corrected')}</small>}</dd></Hint>
      <div><dt>{t('时长','Duration')}</dt><dd className={item.minutes===null?'is-unknown':undefined}>{item.minutes===null?'—':spanText(item.minutes)}</dd></div>
      <div><dt>{t('最近活动','Last activity')}</dt><dd>{formatSnapshotTime(lastAt,lang)}</dd></div>
      <div><dt>{t('会话 ID','Session ID')}</dt><dd><MiddleText text={item.id}/><button type="button" data-asc-copy="id" aria-label={t('复制会话 ID','Copy session ID')} onClick={()=>onCopy('id',item.id)}>{result('id')?copied.ok?<Check size={13} className="tone-text-good"/>:<Warning size={13} className="tone-text-warn"/>:<Copy size={13}/>}</button></dd></div>
    </dl>
    <p className="asc-correct"><span>{t('分类不对？','Wrong category?')}</span><button type="button" className="asc-link" data-asc-copy="command" onClick={()=>onCopy('command',originInspectCommand(item))}>{result('command')??t('复制修正命令','Copy correction command')}</button></p>
    <span className="visually-hidden" role="status">{copied&&result(copied.kind)}</span>
  </div>;
}
export function AuxiliarySessions({lang,client,period,scope,onScope,scenario,retaining,onRetry,signals,StatGrid,preparingDateCopy}) {
  const zh=lang==='zh';const t=(a,b)=>zh?a:b;
  const labels={work:t('工作','Work'),auxiliary:t('辅助','Auxiliary'),all:t('全部','All'),unknown:t('未知','Unknown')};
  const [detail,setDetail]=useState(null);const [copied,setCopied]=useState(null);const [menu,setMenu]=useState(null);
  const origin=useRef(null);const back=useRef(null);const root=useRef(null);const card=useRef(null);
  const area=()=>root.current?.closest('.scroll');
  useEffect(()=>{setDetail(null);setCopied(null);setMenu(null);},[client,period,scenario]);
  useEffect(()=>{if(!menu)return;const close=()=>setMenu(null);window.addEventListener('mousedown',close);return()=>window.removeEventListener('mousedown',close);},[menu]);
  const state=scenario;
  const view=auxiliaryMenuView(client,period,scope,state);
  const data=view?.recent??[];
  const unknown=view?.origin_coverage.unknown_count;
  const minutes=view?.counts.known_duration_ms===null?null:(view?.counts.known_duration_ms??0)/60000;
  const missing=view?.counts.missing_duration_count??0;
  const close=()=>{setDetail(null);setCopied(null);requestAnimationFrame(()=>{
    if(area())area().scrollTop=origin.current.scrollTop;
    (root.current?.querySelector(`[data-asc-id="${origin.current.id}"]`)||root.current?.querySelector('.asc-scope button'))?.focus({preventScroll:true});
  });};
  // 点开只换「最近」卡的内容：焦点给返回，滚动只在卡片没露全时补到刚好露全。
  useLayoutEffect(()=>{
    if(!detail)return;
    back.current?.focus({preventScroll:true});
    const view=area()?.getBoundingClientRect();const box=card.current?.getBoundingClientRect();
    if(!view||!box)return;
    if(box.top<view.top+EDGE)area().scrollTop+=box.top-view.top-EDGE;
    else if(box.bottom>view.bottom-EDGE)area().scrollTop+=Math.min(box.bottom-view.bottom+EDGE,box.top-view.top-EDGE);
  },[detail]);
  const choose=(value)=>{if(state==='loading'||state==='failed')return;onScope(value);setDetail(null);setCopied(null);};
  // 只有「看到的不是所选范围的当前数据」才占一行；其余说明都在提示图标里。
  const noticeState=retaining&&state==='everyday'?'stale':state;
  const notice={stale:t('上次的会话数据','Previous session data')+` · ${view?formatSnapshotTime(view.generated_at,lang):''}`,loading:t(`正在读取${labels.auxiliary}…`,`Loading ${labels.auxiliary}…`),failed:t(`${labels.auxiliary}读取失败，仍显示${labels[scope]}`,`${labels.auxiliary} could not load; still showing ${labels[scope]}`),unavailable:t('会话数据不可用','Session data unavailable')}[noticeState];
  const originNote={unknown:t('来源未确认的会话暂归工作','Sessions with unconfirmed origin stay in Work'),partial:t('部分会话缺少来源信息，暂归工作','Some origin metadata is missing; those sessions stay in Work'),override:t('含手动分类的会话','Includes manually classified sessions'),sourceUnavailable:t('来源信息不可用，未确认的会话暂归工作','Origin metadata unavailable; unconfirmed sessions stay in Work'),inputMismatch:t('来源与会话不同代，未用于隐藏会话','Origin does not match this generation; nothing is hidden by it')}[state];
  const scopeHint=[t('只筛选会话与工作信号，用量和费用始终含全部会话','Filters sessions and work signals only. Usage and cost always include every session.'),t('项目数按当前范围去重','Projects are distinct within this scope'),
    originNote??(unknown>0?t(`${unknown} 个会话来源未确认，暂归工作`,unknown===1?'1 session with unconfirmed origin stays in Work':`${unknown} sessions with unconfirmed origin stay in Work`):null)].filter(Boolean);
  // 与产品的原因词条逐字相同，键是 wire 的 reason_code。
  const reasonText={default_work:t('默认归为工作','Work by default'),maintenance_origin:t('已识别的后台维护来源','Recognized background maintenance origin'),origin_metadata_missing:t('等待自动分类','Waiting for automatic classification'),task_child_unconfirmed:t('任务用途尚未确认；会话保留在工作中','Task purpose unconfirmed; retained in Work'),origin_source_unavailable:t('增强来源暂不可读；会话保留在工作中','Enhancement unavailable; sessions remain in Work'),origin_input_mismatch:t('分类证据与来源代次不匹配','Origin evidence does not match source generation')};
  const open=(item)=>{origin.current={id:item.id,scrollTop:area()?.scrollTop??0};setDetail(item);};
  const copy=async(kind,text)=>{try{await navigator.clipboard.writeText(text);setCopied({kind,ok:true});}catch{setCopied({kind,ok:false});}};
  const copyID=async id=>{setMenu(null);try{await navigator.clipboard.writeText(id);}catch{/* 复制失败时详情里仍可选中 ID */}};
  if(!view)return <section className="panel asc-panel" data-asc-state="legacy" role="status"><div className="card asc-empty"><Warning size={20}/><span>{t('更新 AgentDeck 后才能按范围显示会话','Update AgentDeck to show sessions by scope')}</span></div></section>;
  const stats=[
    {id:'sessions',label:t('会话','Sessions'),value:String(view.counts.sessions)},
    {id:'projects',label:t('项目','Projects'),value:String(view.counts.projects)},
    {id:'duration',label:t('时长','Duration'),value:minutes===null?'—':`${missing>0?'≈':''}${spanText(minutes)}`,hint:missing>0?[t(`${missing} 个会话没有时长记录，未计入`,missing===1?'1 session has no recorded duration and is not counted':`${missing} sessions have no recorded duration and are not counted`)]:null},
  ];
  return <section ref={root} className="panel asc-panel" data-asc-state={state} data-asc-scope={scope} data-asc-publication={view.publication_id} onKeyDown={e=>{if(e.key==='Escape'&&detail){e.stopPropagation();close();}}}>
    <div className="asc-bar">
      <div className="asc-scope" role="group" aria-label={t('会话范围','Session scope')}>
        {['work','auxiliary','all'].map(key=><button type="button" key={key} aria-pressed={scope===key} disabled={['loading','failed'].includes(state)} onClick={()=>choose(key)}>{labels[key]}</button>)}
      </div>
      <Hint id="sessions" as="span" className="hint-icon" label={t('会话范围说明','About session scope')} lines={scopeHint} role="note"><Info size={14}/></Hint>
    </div>
    {!preparingDateCopy && <div className={notice?'asc-notice':'visually-hidden'}>
      {notice&&(state==='loading'?<SpinnerGap size={13} className="spin" aria-hidden="true"/>:<Warning size={13} weight="fill" aria-hidden="true"/>)}
      <span role="status" aria-live="polite" aria-atomic="true">{notice}</span>
      {state==='failed'&&<button type="button" className="asc-link" onClick={onRetry}>{t('重试','Retry')}</button>}
    </div>}
    {preparingDateCopy ? <div className="unavailable" data-history-panel-preparing data-domain-unavailable={period}><p>{preparingDateCopy}</p></div>
      :state==='unavailable'?null:data.length===0?<>
      <div className="card asc-empty"><ChatCircleDots size={22}/><span>{scope==='auxiliary'?t('没有辅助会话','No auxiliary sessions'):scope==='work'?t('没有工作会话','No work sessions'):t('没有会话','No sessions')}</span></div>
    </>:<>
      <div className="asc-stats" data-asc-stats><StatGrid items={stats}/></div>
      {signals}
      <ProjectList key={`${client}/${period}/${scope}`} view={view} lang={lang}/>
      <div className="card asc-list" ref={card}>
        <div className="card-head">{detail?<button type="button" className="asc-back" ref={back} onClick={close}><CaretLeft size={11}/>{t('最近','Recent')}</button>:<span>{t('最近','Recent')}</span>}</div>
        {detail?<SessionDetail item={detail} lang={lang} labels={labels} reason={reasonText[detail.reason]} rule={state==='sourceUnavailable'?t('不可用','Unavailable'):'origin-v1'} copied={copied} onCopy={copy}/>
          :data.slice(0,SHOWN).map((item,index)=><SessionRow key={item.id} item={item} index={index} lang={lang} tag={item.kind==='auxiliary'&&scope==='all'?labels.auxiliary:null} onOpen={()=>open(item)} onMenu={e=>{e.preventDefault();setMenu({id:item.id,x:e.clientX,y:e.clientY});}}/>)}
      </div>
    </>}
    {menu&&<div className="asc-copy-menu" role="menu" style={{left:menu.x,top:menu.y}} onMouseDown={e=>e.stopPropagation()}><button type="button" role="menuitem" onClick={()=>copyID(menu.id)}>{t('复制会话 ID','Copy session ID')}</button></div>}
  </section>;
}
