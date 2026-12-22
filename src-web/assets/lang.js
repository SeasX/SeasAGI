// SeasAGI legal pages (terms / privacy) language navigation.
// Since the per-language static build, every language has its own
// pages (English at the site root, /zh/, /ja/, /ko/) and the legal
// pages follow the same rule and the same default as the main site.
// Switching navigates to the same page in the next language; the
// choice persists in localStorage and is honored on every page.
(function(){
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
