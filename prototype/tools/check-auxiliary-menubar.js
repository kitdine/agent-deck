(async () => {
  const fail=[];let checks=0;
  const tick=()=>new Promise(r=>requestAnimationFrame(()=>requestAnimationFrame(r)));
  const test=(name,ok)=>{checks++;if(!ok)fail.push(name);};
  const stage=document.querySelector('select');
  const scene=async key=>{stage.value=key;stage.dispatchEvent(new Event('change',{bubbles:true}));await tick();};
  const scope=async n=>{document.querySelectorAll('.asc-scope button')[n].click();await tick();};
  // 统计用面板共用的 stat chip；空集合不画统计，数量按 0 读。
  const chips={'[data-asc-count]':'sessions','[data-asc-projects]':'projects','[data-asc-minutes]':'duration'};
  const counted=()=>document.querySelector('[data-stat-chip="sessions"]');
  const val=selector=>document.querySelector('.asc-empty')?'0':document.querySelector(`[data-stat-chip="${chips[selector]}"] [data-stat-line="value"]`)?.textContent;
  const geometry=()=>Array.from(document.querySelectorAll('.asc-panel *')).filter(x=>x.clientWidth&&x.scrollWidth>x.clientWidth+1).length===0;
  const originOf=()=>document.querySelector('[data-hint="origin"]').getAttribute('aria-label');
  const hero=document.querySelector('.hero').textContent;
  for(const state of ['normal','empty','unknown','partial','stale','loading','failed','unavailable','override']) {
    await scene(state);
    for(let n=0;n<3;n++) {await scope(n);test(`${state}/${n} geometry`,geometry());test(`${state}/${n} consumption unchanged`,document.querySelector('.hero').textContent===hero);
      if(state==='unavailable')test('unavailable has no count',!counted());
      else if(['loading','failed'].includes(state))test(`${state} retains Work`,val('[data-asc-count]')==='3'&&document.querySelector('.asc-panel').dataset.ascScope==='work');
      else {const expected=state==='empty'?[0,0,0]:state==='unknown'?[4,0,4]:[3,1,4];test(`${state}/${n} count`,val('[data-asc-count]')===String(expected[n]));}
    }
  }
  await scene('normal');
  const expected=[[[3,1,4],[4,1,5],[4,2,6]],[[2,0,2],[2,0,2],[2,1,3]],[[1,1,2],[2,1,3],[2,1,3]]];
  for(let c=0;c<3;c++)for(let p=0;p<3;p++)for(let s=0;s<3;s++){
    document.querySelectorAll('.segmented.clients button')[c].click();document.querySelectorAll('.segmented.periods button')[p].click();await tick();await scope(s);
    test(`client ${c}/period ${p}/scope ${s}`,val('[data-asc-count]')===String(expected[c][p][s]));
  }
  document.querySelectorAll('.segmented.clients button')[0].click();document.querySelectorAll('.segmented.periods button')[0].click();await tick();await scope(0);
  document.querySelector('[data-asc-id="old-01"]').click();await tick();test('detail focuses back',document.activeElement===document.querySelector('.asc-list .asc-back'));test('detail keeps stats, signals and projects',!!counted()&&!!document.querySelector('.signal-grid')&&!!document.querySelector('[data-asc-projects]')&&!document.querySelector('.asc-row'));
  document.activeElement.click();await tick();test('back restores row focus',document.activeElement?.dataset.ascId==='old-01');
  // 面板够不着底时：点开补滚到整张卡可见，返回回到原来的滚动位置。
  const area=document.querySelector('.popover .scroll');area.style.maxHeight='200px';area.scrollTop=document.querySelector('.asc-list').offsetTop-area.offsetTop-150;await tick();const before=area.scrollTop;
  document.querySelector('[data-asc-id="old-01"]').click();await tick();const scrolled=area.scrollTop;document.activeElement.click();await tick();await tick();
  test('detail scrolls into view',scrolled>before);test('back restores scroll',Math.abs(area.scrollTop-before)<2);area.style.maxHeight='';area.scrollTop=0;
  document.querySelector('[data-asc-id="child-1"]').click();await tick();const childFields=document.querySelectorAll('.asc-detail dd');test('task child remains in Work',document.querySelector('.asc-panel').dataset.ascScope==='work');const childOrigin=originOf();test('task child automatic and effective unknown',/Unknown|未知/.test(childFields[0].textContent)&&/(Automatic: Unknown|自动分类：未知)/.test(childOrigin));test('task child is not a user override',/(Override revision: 0|覆盖版本：0)/.test(childOrigin)&&!/Corrected|已修正/.test(childFields[0].textContent));test('task child reason reachable',/Task-agent session|任务子代理/.test(childOrigin));
  document.activeElement.dispatchEvent(new KeyboardEvent('keydown',{key:'Escape',bubbles:true}));await tick();test('Escape returns',!document.querySelector('.asc-detail')&&document.activeElement?.dataset.ascId==='child-1');
  await scope(1);document.querySelector('[data-tab="usage"]').click();await tick();document.querySelector('[data-tab="sessions"]').click();await tick();test('scope survives tab',val('[data-asc-count]')==='1');
  document.querySelector('.menubar-item').click();await tick();document.querySelector('.menubar-item').click();await tick();test('reopen restores default',document.querySelector('.asc-panel')?.dataset.ascScope==='work');
  await scene('failed');document.querySelector('.asc-notice button').click();await tick();test('retry publishes requested scope',document.querySelector('.asc-panel').dataset.ascScope==='auxiliary'&&val('[data-asc-count]')==='1');
  const recovered=(label,count)=>{
    const panel=document.querySelector('.asc-panel');
    test(`${label}: normal auxiliary selection`,panel.dataset.ascState==='normal'&&panel.dataset.ascScope==='auxiliary');
    test(`${label}: count and controls`,val('[data-asc-count]')===String(count)&&Array.from(panel.querySelectorAll('.asc-scope button')).every(b=>!b.disabled));
    test(`${label}: no stale failure notice`,!(panel.querySelector('.asc-notice')?.textContent??'').match(/could not load|读取失败|previous Work|保留工作/));
  };
  document.querySelector('[data-tab="usage"]').click();await tick();test('retry roundtrip unmounts panel',!document.querySelector('.asc-panel'));
  document.querySelector('[data-tab="sessions"]').click();await tick();recovered('retry tab roundtrip',1);
  test('retry roundtrip retains auxiliary record',!!document.querySelector('[data-asc-id="maint-1"]')&&!document.querySelector('[data-asc-id="task-01"]'));
  for(let c=0;c<3;c++)for(let p=0;p<3;p++){
    document.querySelectorAll('.segmented.clients button')[c].click();document.querySelectorAll('.segmented.periods button')[p].click();await tick();
    recovered(`retry client ${c}/period ${p}`,expected[c][p][1]);
  }
  document.querySelector('.menubar-item').click();await tick();document.querySelector('.menubar-item').click();await tick();
  test('new failed fixture reopens consistently',document.querySelector('.asc-panel').dataset.ascState==='failed'&&document.querySelector('.asc-panel').dataset.ascScope==='work'&&val('[data-asc-count]')==='3');
  await scene('normal');await scope(1);
  document.querySelector('.menubar-item').click();await tick();document.querySelector('.menubar-item').click();await tick();
  test('normal reopen restores default after recovery',document.querySelector('.asc-panel').dataset.ascState==='normal'&&document.querySelector('.asc-panel').dataset.ascScope==='work');
  for(const state of ['legacy','defaultUnknown']){
    await scene(state);test(state+' has no classified counts',!counted());test(state+' has no guessed scope controls',!document.querySelector('.asc-scope'));
    document.querySelector('[data-tab="usage"]').click();await tick();document.querySelector('[data-tab="sessions"]').click();await tick();test(state+' survives tab',!counted());
  }
  for(const state of ['sourceUnavailable','inputMismatch']){
    await scene(state);
    for(let s=0;s<3;s++){await scope(s);test(state+'/'+s+' conservative membership',val('[data-asc-count]')===String([4,0,4][s]));test(state+'/'+s+' geometry',geometry());}
    await scope(0);document.querySelector('[data-asc-id="maint-1"]').click();await tick();
    const origin=originOf();test(state+' automatic remains unknown',/(Automatic: Unknown|自动分类：未知)/.test(origin));
    if(state==='sourceUnavailable')test('missing rule unavailable',/(Rule version: Unavailable|规则版本：不可用)/.test(origin));
    let copied='';Object.defineProperty(navigator,'clipboard',{configurable:true,value:{writeText:async value=>{copied=value;}}});
    document.querySelector('[data-asc-copy="command"]').click();await tick();test('copy explicit ID and quoted arguments',copied==="agentdeck session classify --id 'maint-1' --client 'claude'");
  }
  await scene('normal');document.querySelectorAll('.segmented.clients button')[2].click();await tick();await scope(0);test('all missing durations not zero',val('[data-asc-minutes]')==='—');
  document.querySelectorAll('.segmented.clients button')[0].click();await tick();
  return {checks,failures:fail,lang:document.querySelector('main').dataset.theme};
})()
