// SeasAGI model index page script (extracted from app.js when the site
// was split into per-tab static pages; loaded only by model-index.html).
// Pages are single-language since the per-language static build, so the
// live table renders only the page's own language.
// Note: the site response header sets script-src 'self', so this file must be external.
// AI model index — same-origin API; supports category tab switching ("Overall" is the backend's cross-category aggregate ranking).
// The section and nav/footer entries stay visible at all times; when there is no data or the request fails, show an empty state (#miEmpty) instead of hiding the whole block.
(function(){
  var sec=document.getElementById("model-index");
  if(!sec)return;
  var tabsBox=document.getElementById("miTabs");
  var dataBox=document.getElementById("miData");
  var emptyBox=document.getElementById("miEmpty");
  function el(tag,cls,text){var n=document.createElement(tag);if(cls)n.className=cls;if(text!=null)n.textContent=text;return n}
  function langs(m){var l=document.documentElement.lang||"en";var k=l.indexOf("zh")===0?"zh":l.indexOf("ja")===0?"ja":l.indexOf("ko")===0?"ko":"en";return document.createTextNode(m[k]||m.en||"")}
  // Distinguish a missing endpoint (404), a failing service (5xx) and a network outage, so visitors
  // get an actionable message instead of the generic "syncing" placeholder.
  var MI_ERRORS={
    notfound:{en:"The index API is not available on this deployment.",zh:"当前部署未开放指数接口。",ja:"このデプロイでは指数 API が利用できません。",ko:"현재 배포에서는 지수 API를 제공하지 않습니다."},
    server:{en:"The index service is temporarily unavailable. Please try again later.",zh:"指数服务暂时不可用，请稍后重试。",ja:"指数サービスは一時的に利用できません。しばらくしてから再試行してください。",ko:"지수 서비스를 일시적으로 사용할 수 없습니다. 잠시 후 다시 시도하세요."},
    offline:{en:"Network unavailable. Check your connection and retry.",zh:"网络连接失败，请检查网络后重试。",ja:"ネットワークに接続できません。接続を確認して再試行してください。",ko:"네트워크에 연결할 수 없습니다. 연결을 확인한 후 다시 시도하세요."}
  };
  function showEmpty(kind){
    if(dataBox)dataBox.hidden=true;
    if(emptyBox)emptyBox.hidden=false;
    var syncing=document.getElementById("miSyncing");
    var errBox=document.getElementById("miError");
    if(syncing)syncing.hidden=!!kind;
    if(errBox){
      errBox.hidden=!kind;
      errBox.innerHTML="";
      if(kind)errBox.appendChild(langs(MI_ERRORS[kind]||MI_ERRORS.server));
    }
  }
  function showData(){if(dataBox)dataBox.hidden=false;if(emptyBox)emptyBox.hidden=true;}
  var EV={sufficient:{en:"Sufficient",zh:"较充分",ja:"十分",ko:"충분"},accumulating:{en:"Accumulating",zh:"持续积累",ja:"蓄積中",ko:"축적 중"},sensitive:{en:"Sensitive",zh:"证据敏感",ja:"センシティブ",ko:"민감"}};
  function price(v){return v>0?("¥"+v):"–"}
  // Aligned with the backend validCategories; "overall" is produced by the backend's cross-category aggregation.
  var CATEGORIES=[
    {key:"overall",en:"Overall",zh:"综合",ja:"総合",ko:"종합"},
    {key:"coding",en:"Coding",zh:"编程",ja:"コーディング",ko:"코딩"},
    {key:"reasoning",en:"Reasoning",zh:"推理",ja:"推論",ko:"추론"},
    {key:"knowledge",en:"Knowledge",zh:"知识",ja:"知識",ko:"지식"},
    {key:"professional",en:"Professional",zh:"专业办公",ja:"専門業務",ko:"전문 업무"},
    {key:"vision",en:"Vision",zh:"视觉",ja:"視覚",ko:"비전"},
    {key:"multilingual",en:"Multilingual",zh:"多语言",ja:"多言語",ko:"다국어"}
  ];
  var tabEls={};
  function setActive(cat){for(var k in tabEls){if(tabEls[k])tabEls[k].classList.toggle("active",k===cat);}}
  function renderTabs(){
    if(!tabsBox)return;
    for(var i=0;i<CATEGORIES.length;i++){(function(cat){
      var b=el("button","mi-tab");b.type="button";b.setAttribute("role","tab");
      b.appendChild(langs(cat));
      b.addEventListener("click",function(){load(cat.key)});
      tabsBox.appendChild(b);tabEls[cat.key]=b;
    })(CATEGORIES[i]);}
  }
  function render(entries,data){
    var provs={};for(var i=0;i<entries.length;i++){if(entries[i].provider)provs[entries[i].provider]=1}
    var total=(typeof data.count==="number")?data.count:entries.length;
    document.getElementById("miStatModels").textContent=total;
    document.getElementById("miStatProviders").textContent=Object.keys(provs).length;
    document.getElementById("miStatUpdated").textContent=(String(data.updated_at||"").slice(0,10))||"–";
    // The table is intentionally capped at 15 rows; state that up front so the stat card total is not
    // mistaken for the number of visible rows.
    var topNote=document.getElementById("miTopNote");
    if(topNote){
      topNote.innerHTML="";
      topNote.appendChild(langs({
        en:"Showing consensus TOP 15 of "+total+" models",
        zh:"展示共识指数 TOP 15，共 "+total+" 个模型",
        ja:"コンセンサス指数 TOP 15 を表示（全 "+total+" モデル）",
        ko:"컨센서스 지수 TOP 15 표시 (총 "+total+"개 모델)"
      }));
    }
    var body=document.getElementById("miBody");
    body.innerHTML="";
    entries.slice(0,15).forEach(function(e){
      var tr=document.createElement("tr");
      var tdr=document.createElement("td");
      tdr.appendChild(el("span","mi-rank"+(e.rank<=3?" top"+e.rank:" plain"),String(e.rank||"–")));
      tr.appendChild(tdr);
      var tdm=document.createElement("td");
      if(e.provider_logo){var img=document.createElement("img");img.className="mi-logo";img.alt="";img.src=e.provider_logo;img.onerror=function(){if(img.parentNode)img.parentNode.removeChild(img)};tdm.appendChild(img)}
      tdm.appendChild(el("span","mi-model",e.model_name||"–"));
      tr.appendChild(tdm);
      tr.appendChild(el("td","mi-provider",e.provider||"–"));
      tr.appendChild(el("td",null,String(e.release_date||"").slice(0,10)||"–"));
      var tde=document.createElement("td");
      var raw=e.evidence_status?String(e.evidence_status):"";
      var ev=EV[raw]||{en:raw||"–",zh:raw||"–",ja:raw||"–",ko:raw||"–"};
      tde.appendChild(langs(ev));
      if(e.eval_count>0){tde.appendChild(document.createTextNode(" · "+e.eval_count))}
      tr.appendChild(tde);
      tr.appendChild(el("td",null,price(e.input_price)));
      tr.appendChild(el("td",null,price(e.output_price)));
      tr.appendChild(el("td","mi-score",e.consensus_score>0?Number(e.consensus_score).toFixed(1):"–"));
      body.appendChild(tr);
    });
  }
  function load(cat){
    setActive(cat);
    fetch('/api/v1/model-index?category='+encodeURIComponent(cat)).then(function(r){
      if(!r.ok){var err=new Error("HTTP "+r.status);err.status=r.status;throw err}
      return r.json()
    }).then(function(d){
      var data=d&&d.data?d.data:{};
      var entries=data.entries||[];
      if(!entries.length){showEmpty();return}
      render(entries,data);
      showData();
    }).catch(function(err){
      var kind=err&&err.status===404?"notfound":(err&&err.status?"server":"offline");
      showEmpty(kind);
    });
  }
  renderTabs();
  load("overall");
})();
