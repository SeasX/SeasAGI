// SeasAGI official website homepage script.
// Note: the site response header sets script-src 'self', so this file must be external and must not use inline event attributes.
(function(){
// header scroll shadow
var h=document.querySelector(".site-header");
if(h){function s(){h.classList.toggle("scrolled",window.scrollY>8);}window.addEventListener("scroll",s,{passive:true});s();}

// language toggle (en → zh → ja → ko → en) + URL ?lang= sync
var _langCycle=["en","zh","ja","ko"];
var _langBtn={en:"中文",zh:"日本語",ja:"한국어",ko:"English"};
var _langHtml={en:"en",zh:"zh-CN",ja:"ja",ko:"ko"};
function setLang(lang,skipUrl){
  if(_langCycle.indexOf(lang)<0){lang="en";}
  var b=document.body;
  for(var j=0;j<_langCycle.length;j++){b.classList.remove("lang-"+_langCycle[j]);}
  if(lang!=="en"){b.classList.add("lang-"+lang);}
  var nxt=_langCycle[(_langCycle.indexOf(lang)+1)%_langCycle.length];
  document.getElementById("langToggle").textContent=_langBtn[nxt];
  document.documentElement.lang=_langHtml[lang];
  if(!skipUrl&&window.history&&history.replaceState){
    history.replaceState(null,"",location.pathname+(lang==="en"?"":"?lang="+lang)+location.hash);
  }
}
function toggleLang(){var b=document.body;var cur="en";for(var i=0;i<_langCycle.length;i++){if(b.classList.contains("lang-"+_langCycle[i])){cur=_langCycle[i];break;}}setLang(_langCycle[(_langCycle.indexOf(cur)+1)%_langCycle.length]);}
// honor ?lang=xx on load so hreflang/alternate URLs render the right language
(function(){var m=/[?&]lang=(en|zh|ja|ko)(?:&|$)/.exec(location.search);if(m){setLang(m[1],true);}})();

var langToggle=document.getElementById("langToggle");
if(langToggle){langToggle.addEventListener("click",toggleLang);}

var menuToggle=document.getElementById("menuToggle");
var sidePanel=document.getElementById("sidePanel");
if(menuToggle&&sidePanel){
  menuToggle.addEventListener("click",function(){
    var open=sidePanel.classList.toggle("open");
    sidePanel.setAttribute("aria-hidden",open?"false":"true");
  });
  document.addEventListener("click",function(e){
    if(sidePanel.classList.contains("open")&&!sidePanel.contains(e.target)&&e.target!==menuToggle){
      sidePanel.classList.remove("open");
      sidePanel.setAttribute("aria-hidden","true");
    }
  });
}

var quickInput=document.getElementById("quickInput");
var quickInputField=document.getElementById("quickInputField");
if(quickInput&&quickInputField){
  quickInput.addEventListener("submit",function(e){
    e.preventDefault();
    var value=quickInputField.value.trim();
    if(!value)return;
    quickInputField.value="";
    quickInputField.placeholder="Got it — configure a channel to start.";
  });
}

// enterprise modal
var entModal=document.getElementById("entModal");
function showEntForm(){if(entModal){entModal.classList.add("open")}}
function hideEntForm(){if(entModal){entModal.classList.remove("open")}}
var entForm=document.getElementById("entForm");
function submitEntForm(){var form=entForm;if(!form)return;var data={company_name:form.cname.value,contact_name:form.contact.value,email:form.email.value,team_size:form.tsize.value,use_case:form.ucase.value,message:form.msg.value};fetch('/api/v1/checkout/enterprise-lead',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(data)}).then(function(r){return r.json()}).then(function(r){alert(r.message||r.message_zh||'Submitted');hideEntForm();form.reset()}).catch(function(){alert('Submission failed. Please email us directly.')})}
if(entModal){
  entModal.addEventListener("click",function(e){if(e.target===this)hideEntForm()});
  var entClose=entModal.querySelector(".modal-close");
  if(entClose){entClose.addEventListener("click",hideEntForm);}
}
if(entForm){entForm.addEventListener("submit",function(e){e.preventDefault();submitEntForm();});}

// AI model index — same-origin API; supports category tab switching ("Overall" is the backend's cross-category aggregate ranking).
// The section and nav/footer entries stay visible at all times; when there is no data or the request fails, show an empty state (#miEmpty) instead of hiding the whole block.
(function(){
  var sec=document.getElementById("model-index");
  if(!sec)return;
  var tabsBox=document.getElementById("miTabs");
  var dataBox=document.getElementById("miData");
  var emptyBox=document.getElementById("miEmpty");
  function el(tag,cls,text){var n=document.createElement(tag);if(cls)n.className=cls;if(text!=null)n.textContent=text;return n}
  function langs(m){var f=document.createDocumentFragment();var o=["en","zh","ja","ko"];for(var i=0;i<o.length;i++){f.appendChild(el("span","lang-"+o[i]+"-i",m[o[i]]))}return f}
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
})();
