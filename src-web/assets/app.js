// SeasAGI official website shared script (all pages since the per-tab static split).
// Note: the site response header sets script-src 'self', so this file must be external and must not use inline event attributes.
(function(){
// header scroll shadow
var h=document.querySelector(".site-header");
if(h){function s(){h.classList.toggle("scrolled",window.scrollY>8);}window.addEventListener("scroll",s,{passive:true});s();}

// language: each language has its own static pages (English at the
// site root, /zh/, /ja/ and /ko/ for the others) so search engines and
// AI crawlers index one clean language per URL. Switching navigates to
// the same page in the next language. The choice persists in
// localStorage and is honored on every page, so it stays global.
var _langCycle=["en","zh","ja","ko"];
var _langBtn={en:"\u4e2d\u6587",zh:"\u65e5\u672c\u8a9e",ja:"\ud55c\uad6d\uc5b4",ko:"English"};
function _validLang(l){return _langCycle.indexOf(l)>=0?l:null}
function _pageLang(){var l=document.documentElement.lang||"en";if(l.indexOf("zh")===0)return "zh";if(l.indexOf("ja")===0)return "ja";if(l.indexOf("ko")===0)return "ko";return "en"}
function _langURL(target){
  var path=location.pathname.replace(/^\/(zh|ja|ko)(\/|$)/,"/");
  if(path.charAt(0)!=="/")path="/"+path;
  var url=(target==="en"?"":"/"+target)+path;
  var parts=location.search.replace(/^\?/,"").split("&");var keep=[];
  for(var i=0;i<parts.length;i++){if(parts[i]&&parts[i].indexOf("lang=")!==0)keep.push(parts[i])}
  if(keep.length)url+="?"+keep.join("&");
  return url+location.hash;
}
function _saveLang(l){try{localStorage.setItem("seasagi-lang",l)}catch(e){}}
(function(){
  var cur=_pageLang();
  var m=/[?&]lang=(en|zh|ja|ko)(?:&|$)/.exec(location.search);
  var want=m?m[1]:null;
  if(!want){try{want=_validLang(localStorage.getItem("seasagi-lang"))}catch(e){}}
  if(want&&want!==cur){_saveLang(want);location.replace(_langURL(want));return;}
  var btn=document.getElementById("langToggle");
  if(btn){
    var nxt=_langCycle[(_langCycle.indexOf(cur)+1)%_langCycle.length];
    btn.textContent=_langBtn[cur];
    btn.addEventListener("click",function(){_saveLang(nxt);location.href=_langURL(nxt);});
  }
})();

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
    quickInputField.placeholder=({en:"Got it — configure a channel to start.",zh:"收到 — 配置一个通道就能开始。",ja:"受け取りました — チャネルを設定すると始められます。",ko:"받았어요 — 채널을 설정하면 시작할 수 있어요."})[_pageLang()]||"Got it — configure a channel to start.";
  });
}

// enterprise modal
var entModal=document.getElementById("entModal");
function showEntForm(){if(entModal){entModal.classList.add("open")}}
function hideEntForm(){if(entModal){entModal.classList.remove("open")}}
var entForm=document.getElementById("entForm");
function submitEntForm(){var form=entForm;if(!form)return;var data={company_name:form.cname.value,contact_name:form.contact.value,email:form.email.value,team_size:form.tsize.value,use_case:form.ucase.value,message:form.msg.value};var btn=form.querySelector('[type="submit"]');if(btn)btn.disabled=true;fetch('/api/v1/checkout/enterprise-lead',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(data)}).then(function(r){return r.json().catch(function(){return{}}).then(function(body){if(!r.ok)throw new Error(body.error||('HTTP '+r.status));return body})}).then(function(r){alert(r.message||r.message_zh||'Submitted');hideEntForm();form.reset()}).catch(function(){alert('Submission failed. Please email us directly.')}).then(function(){if(btn)btn.disabled=false})}
if(entModal){
  entModal.addEventListener("click",function(e){if(e.target===this)hideEntForm()});
  var entClose=entModal.querySelector(".modal-close");
  if(entClose){entClose.addEventListener("click",hideEntForm);}
}
if(entForm){entForm.addEventListener("submit",function(e){e.preventDefault();submitEntForm();});}
var entOpeners=document.querySelectorAll("[data-ent-open]");
for(var oi=0;oi<entOpeners.length;oi++){entOpeners[oi].addEventListener("click",showEntForm);entOpeners[oi].addEventListener("keydown",function(e){if(e.key==="Enter"||e.key===" "){e.preventDefault();showEntForm();}});}
})();
