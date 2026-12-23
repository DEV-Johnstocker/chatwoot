/*! Made by ai-service/web, do not edit. Licences: ai-service/NOTICE. Contains: @awesome.me/webawesome@3.16.0, @floating-ui/core@1.8.1, @floating-ui/dom@1.8.1, @floating-ui/utils@0.2.13, @lit/reactive-element@2.1.2, @shoelace-style/localize@3.2.3, composed-offset-position@0.0.6, lit-element@4.2.2, lit-html@3.3.3, nanoid@5.1.16 */
(()=>{var Ve=new Set,Rt=new Map,ot,Fe="ltr",je="en",wi=typeof MutationObserver<"u"&&typeof document<"u"&&typeof document.documentElement<"u";if(wi){let t=new MutationObserver(yi);Fe=document.documentElement.dir||"ltr",je=document.documentElement.lang||navigator.language,t.observe(document.documentElement,{attributes:!0,attributeFilter:["dir","lang"]})}function pt(...t){t.map(e=>{let i=e.$code.toLowerCase();Rt.has(i)?Rt.set(i,Object.assign(Object.assign({},Rt.get(i)),e)):Rt.set(i,e),ot||(ot=e)}),yi()}function yi(){wi&&(Fe=document.documentElement.dir||"ltr",je=document.documentElement.lang||navigator.language),[...Ve.keys()].map(t=>{typeof t.requestUpdate=="function"&&t.requestUpdate()})}var re=class{constructor(e){this.host=e,this.host.addController(this)}hostConnected(){Ve.add(this.host)}hostDisconnected(){Ve.delete(this.host)}dir(){return`${this.host.dir||Fe}`.toLowerCase()}lang(){let e=`${this.host.lang||je}`.toLowerCase().replace(/_/g,"-");try{return new Intl.Locale(e),e}catch{return ot?ot.$code.toLowerCase():"en"}}getTranslationData(e){var i,o;let n;try{n=new Intl.Locale(e.replace(/_/g,"-"))}catch{return{locale:void 0,language:"",region:"",primary:void 0,secondary:void 0}}let r=n.language.toLowerCase(),a=(o=(i=n.region)===null||i===void 0?void 0:i.toLowerCase())!==null&&o!==void 0?o:"",s=Rt.get(`${r}-${a}`),l=Rt.get(r);return{locale:n,language:r,region:a,primary:s,secondary:l}}exists(e,i){var o;let{primary:n,secondary:r}=this.getTranslationData((o=i.lang)!==null&&o!==void 0?o:this.lang());return i=Object.assign({includeFallback:!1},i),!!(n&&n[e]||r&&r[e]||i.includeFallback&&ot&&ot[e])}term(e,...i){let{primary:o,secondary:n}=this.getTranslationData(this.lang()),r;if(o&&o[e])r=o[e];else if(n&&n[e])r=n[e];else if(ot&&ot[e])r=ot[e];else return console.error(`No translation found for: ${String(e)}`),String(e);return typeof r=="function"?r(...i):r}date(e,i){return e=new Date(e),new Intl.DateTimeFormat(this.lang(),i).format(e)}number(e,i){return e=Number(e),isNaN(e)?"":new Intl.NumberFormat(this.lang(),i).format(e)}relativeTime(e,i,o){return new Intl.RelativeTimeFormat(this.lang(),o).format(e,i)}};pt({$code:"th",$name:"ไทย",$dir:"ltr",close:"ปิด",loading:"กำลังโหลด"});var xi=class extends Event{constructor(t){super("wa-select",{bubbles:!0,cancelable:!0,composed:!0}),this.detail=t}};function*Bt(t=document.activeElement){t!=null&&(yield t,"shadowRoot"in t&&t.shadowRoot&&t.shadowRoot.mode!=="closed"&&(yield*Bt(t.shadowRoot.activeElement)))}var ae=globalThis,se=ae.ShadowRoot&&(ae.ShadyCSS===void 0||ae.ShadyCSS.nativeShadow)&&"adoptedStyleSheets"in Document.prototype&&"replace"in CSSStyleSheet.prototype,Xe=Symbol(),Si=new WeakMap,Ut=class{constructor(e,i,o){if(this._$cssResult$=!0,o!==Xe)throw Error("CSSResult is not constructable. Use `unsafeCSS` or `css` instead.");this.cssText=e,this.t=i}get styleSheet(){let e=this.o,i=this.t;if(se&&e===void 0){let o=i!==void 0&&i.length===1;o&&(e=Si.get(i)),e===void 0&&((this.o=e=new CSSStyleSheet).replaceSync(this.cssText),o&&Si.set(i,e))}return e}toString(){return this.cssText}},Ei=t=>new Ut(typeof t=="string"?t:t+"",void 0,Xe),z=(t,...e)=>{let i=t.length===1?t[0]:e.reduce((o,n,r)=>o+(a=>{if(a._$cssResult$===!0)return a.cssText;if(typeof a=="number")return a;throw Error("Value passed to 'css' function must be a 'css' function result: "+a+". Use 'unsafeCSS' to pass non-literal values, but take care to ensure page security.")})(n)+t[r+1],t[0]);return new Ut(i,t,Xe)},Ai=(t,e)=>{if(se)t.adoptedStyleSheets=e.map(i=>i instanceof CSSStyleSheet?i:i.styleSheet);else for(let i of e){let o=document.createElement("style"),n=ae.litNonce;n!==void 0&&o.setAttribute("nonce",n),o.textContent=i.cssText,t.appendChild(o)}},Ye=se?t=>t:t=>t instanceof CSSStyleSheet?(e=>{let i="";for(let o of e.cssRules)i+=o.cssText;return Ei(i)})(t):t;var{is:en,defineProperty:on,getOwnPropertyDescriptor:nn,getOwnPropertyNames:rn,getOwnPropertySymbols:an,getPrototypeOf:sn}=Object,le=globalThis,Ci=le.trustedTypes,ln=Ci?Ci.emptyScript:"",cn=le.reactiveElementPolyfillSupport,Ht=(t,e)=>t,qt={toAttribute(t,e){switch(e){case Boolean:t=t?ln:null;break;case Object:case Array:t=t==null?t:JSON.stringify(t)}return t},fromAttribute(t,e){let i=t;switch(e){case Boolean:i=t!==null;break;case Number:i=t===null?null:Number(t);break;case Object:case Array:try{i=JSON.parse(t)}catch{i=null}}return i}},ce=(t,e)=>!en(t,e),$i={attribute:!0,type:String,converter:qt,reflect:!1,useDefault:!1,hasChanged:ce};Symbol.metadata??=Symbol("metadata"),le.litPropertyMetadata??=new WeakMap;var nt=class extends HTMLElement{static addInitializer(e){this._$Ei(),(this.l??=[]).push(e)}static get observedAttributes(){return this.finalize(),this._$Eh&&[...this._$Eh.keys()]}static createProperty(e,i=$i){if(i.state&&(i.attribute=!1),this._$Ei(),this.prototype.hasOwnProperty(e)&&((i=Object.create(i)).wrapped=!0),this.elementProperties.set(e,i),!i.noAccessor){let o=Symbol(),n=this.getPropertyDescriptor(e,o,i);n!==void 0&&on(this.prototype,e,n)}}static getPropertyDescriptor(e,i,o){let{get:n,set:r}=nn(this.prototype,e)??{get(){return this[i]},set(a){this[i]=a}};return{get:n,set(a){let s=n?.call(this);r?.call(this,a),this.requestUpdate(e,s,o)},configurable:!0,enumerable:!0}}static getPropertyOptions(e){return this.elementProperties.get(e)??$i}static _$Ei(){if(this.hasOwnProperty(Ht("elementProperties")))return;let e=sn(this);e.finalize(),e.l!==void 0&&(this.l=[...e.l]),this.elementProperties=new Map(e.elementProperties)}static finalize(){if(this.hasOwnProperty(Ht("finalized")))return;if(this.finalized=!0,this._$Ei(),this.hasOwnProperty(Ht("properties"))){let i=this.properties,o=[...rn(i),...an(i)];for(let n of o)this.createProperty(n,i[n])}let e=this[Symbol.metadata];if(e!==null){let i=litPropertyMetadata.get(e);if(i!==void 0)for(let[o,n]of i)this.elementProperties.set(o,n)}this._$Eh=new Map;for(let[i,o]of this.elementProperties){let n=this._$Eu(i,o);n!==void 0&&this._$Eh.set(n,i)}this.elementStyles=this.finalizeStyles(this.styles)}static finalizeStyles(e){let i=[];if(Array.isArray(e)){let o=new Set(e.flat(1/0).reverse());for(let n of o)i.unshift(Ye(n))}else e!==void 0&&i.push(Ye(e));return i}static _$Eu(e,i){let o=i.attribute;return o===!1?void 0:typeof o=="string"?o:typeof e=="string"?e.toLowerCase():void 0}constructor(){super(),this._$Ep=void 0,this.isUpdatePending=!1,this.hasUpdated=!1,this._$Em=null,this._$Ev()}_$Ev(){this._$ES=new Promise(e=>this.enableUpdating=e),this._$AL=new Map,this._$E_(),this.requestUpdate(),this.constructor.l?.forEach(e=>e(this))}addController(e){(this._$EO??=new Set).add(e),this.renderRoot!==void 0&&this.isConnected&&e.hostConnected?.()}removeController(e){this._$EO?.delete(e)}_$E_(){let e=new Map,i=this.constructor.elementProperties;for(let o of i.keys())this.hasOwnProperty(o)&&(e.set(o,this[o]),delete this[o]);e.size>0&&(this._$Ep=e)}createRenderRoot(){let e=this.shadowRoot??this.attachShadow(this.constructor.shadowRootOptions);return Ai(e,this.constructor.elementStyles),e}connectedCallback(){this.renderRoot??=this.createRenderRoot(),this.enableUpdating(!0),this._$EO?.forEach(e=>e.hostConnected?.())}enableUpdating(e){}disconnectedCallback(){this._$EO?.forEach(e=>e.hostDisconnected?.())}attributeChangedCallback(e,i,o){this._$AK(e,o)}_$ET(e,i){let o=this.constructor.elementProperties.get(e),n=this.constructor._$Eu(e,o);if(n!==void 0&&o.reflect===!0){let r=(o.converter?.toAttribute!==void 0?o.converter:qt).toAttribute(i,o.type);this._$Em=e,r==null?this.removeAttribute(n):this.setAttribute(n,r),this._$Em=null}}_$AK(e,i){let o=this.constructor,n=o._$Eh.get(e);if(n!==void 0&&this._$Em!==n){let r=o.getPropertyOptions(n),a=typeof r.converter=="function"?{fromAttribute:r.converter}:r.converter?.fromAttribute!==void 0?r.converter:qt;this._$Em=n;let s=a.fromAttribute(i,r.type);this[n]=s??this._$Ej?.get(n)??s,this._$Em=null}}requestUpdate(e,i,o,n=!1,r){if(e!==void 0){let a=this.constructor;if(n===!1&&(r=this[e]),o??=a.getPropertyOptions(e),!((o.hasChanged??ce)(r,i)||o.useDefault&&o.reflect&&r===this._$Ej?.get(e)&&!this.hasAttribute(a._$Eu(e,o))))return;this.C(e,i,o)}this.isUpdatePending===!1&&(this._$ES=this._$EP())}C(e,i,{useDefault:o,reflect:n,wrapped:r},a){o&&!(this._$Ej??=new Map).has(e)&&(this._$Ej.set(e,a??i??this[e]),r!==!0||a!==void 0)||(this._$AL.has(e)||(this.hasUpdated||o||(i=void 0),this._$AL.set(e,i)),n===!0&&this._$Em!==e&&(this._$Eq??=new Set).add(e))}async _$EP(){this.isUpdatePending=!0;try{await this._$ES}catch(i){Promise.reject(i)}let e=this.scheduleUpdate();return e!=null&&await e,!this.isUpdatePending}scheduleUpdate(){return this.performUpdate()}performUpdate(){if(!this.isUpdatePending)return;if(!this.hasUpdated){if(this.renderRoot??=this.createRenderRoot(),this._$Ep){for(let[n,r]of this._$Ep)this[n]=r;this._$Ep=void 0}let o=this.constructor.elementProperties;if(o.size>0)for(let[n,r]of o){let{wrapped:a}=r,s=this[n];a!==!0||this._$AL.has(n)||s===void 0||this.C(n,void 0,r,s)}}let e=!1,i=this._$AL;try{e=this.shouldUpdate(i),e?(this.willUpdate(i),this._$EO?.forEach(o=>o.hostUpdate?.()),this.update(i)):this._$EM()}catch(o){throw e=!1,this._$EM(),o}e&&this._$AE(i)}willUpdate(e){}_$AE(e){this._$EO?.forEach(i=>i.hostUpdated?.()),this.hasUpdated||(this.hasUpdated=!0,this.firstUpdated(e)),this.updated(e)}_$EM(){this._$AL=new Map,this.isUpdatePending=!1}get updateComplete(){return this.getUpdateComplete()}getUpdateComplete(){return this._$ES}shouldUpdate(e){return!0}update(e){this._$Eq&&=this._$Eq.forEach(i=>this._$ET(i,this[i])),this._$EM()}updated(e){}firstUpdated(e){}};nt.elementStyles=[],nt.shadowRootOptions={mode:"open"},nt[Ht("elementProperties")]=new Map,nt[Ht("finalized")]=new Map,cn?.({ReactiveElement:nt}),(le.reactiveElementVersions??=[]).push("2.1.2");var Ge=globalThis,ki=t=>t,de=Ge.trustedTypes,_i=de?de.createPolicy("lit-html",{createHTML:t=>t}):void 0,Qe="$lit$",rt=`lit$${Math.random().toFixed(9).slice(2)}$`,Ze="?"+rt,dn=`<${Ze}>`,bt=document,Vt=()=>bt.createComment(""),Ft=t=>t===null||typeof t!="object"&&typeof t!="function",Je=Array.isArray,Li=t=>Je(t)||typeof t?.[Symbol.iterator]=="function",Ke=`[ 	
\f\r]`,Wt=/<(?:(!--|\/[^a-zA-Z])|(\/?[a-zA-Z][^>\s]*)|(\/?$))/g,Pi=/-->/g,zi=/>/g,ft=RegExp(`>|${Ke}(?:([^\\s"'>=/]+)(${Ke}*=${Ke}*(?:[^ 	
\f\r"'\`<>=]|("|')|))|$)`,"g"),Ri=/'/g,Oi=/"/g,Di=/^(?:script|style|textarea|title)$/i,ti=t=>(e,...i)=>({_$litType$:t,strings:e,values:i}),_=ti(1),Ii=ti(2),Mi=ti(3),at=Symbol.for("lit-noChange"),O=Symbol.for("lit-nothing"),Ti=new WeakMap,gt=bt.createTreeWalker(bt,129);function Ni(t,e){if(!Je(t)||!t.hasOwnProperty("raw"))throw Error("invalid template strings array");return _i!==void 0?_i.createHTML(e):e}var Bi=(t,e)=>{let i=t.length-1,o=[],n,r=e===2?"<svg>":e===3?"<math>":"",a=Wt;for(let s=0;s<i;s++){let l=t[s],u,c,m=-1,p=0;for(;p<l.length&&(a.lastIndex=p,c=a.exec(l),c!==null);)p=a.lastIndex,a===Wt?c[1]==="!--"?a=Pi:c[1]!==void 0?a=zi:c[2]!==void 0?(Di.test(c[2])&&(n=RegExp("</"+c[2],"g")),a=ft):c[3]!==void 0&&(a=ft):a===ft?c[0]===">"?(a=n??Wt,m=-1):c[1]===void 0?m=-2:(m=a.lastIndex-c[2].length,u=c[1],a=c[3]===void 0?ft:c[3]==='"'?Oi:Ri):a===Oi||a===Ri?a=ft:a===Pi||a===zi?a=Wt:(a=ft,n=void 0);let f=a===ft&&t[s+1].startsWith("/>")?" ":"";r+=a===Wt?l+dn:m>=0?(o.push(u),l.slice(0,m)+Qe+l.slice(m)+rt+f):l+rt+(m===-2?s:f)}return[Ni(t,r+(t[i]||"<?>")+(e===2?"</svg>":e===3?"</math>":"")),o]},jt=class t{constructor({strings:e,_$litType$:i},o){let n;this.parts=[];let r=0,a=0,s=e.length-1,l=this.parts,[u,c]=Bi(e,i);if(this.el=t.createElement(u,o),gt.currentNode=this.el.content,i===2||i===3){let m=this.el.content.firstChild;m.replaceWith(...m.childNodes)}for(;(n=gt.nextNode())!==null&&l.length<s;){if(n.nodeType===1){if(n.hasAttributes())for(let m of n.getAttributeNames())if(m.endsWith(Qe)){let p=c[a++],f=n.getAttribute(m).split(rt),g=/([.?@])?(.*)/.exec(p);l.push({type:1,index:r,name:g[2],strings:f,ctor:g[1]==="."?me:g[1]==="?"?he:g[1]==="@"?pe:wt}),n.removeAttribute(m)}else m.startsWith(rt)&&(l.push({type:6,index:r}),n.removeAttribute(m));if(Di.test(n.tagName)){let m=n.textContent.split(rt),p=m.length-1;if(p>0){n.textContent=de?de.emptyScript:"";for(let f=0;f<p;f++)n.append(m[f],Vt()),gt.nextNode(),l.push({type:2,index:++r});n.append(m[p],Vt())}}}else if(n.nodeType===8)if(n.data===Ze)l.push({type:2,index:r});else{let m=-1;for(;(m=n.data.indexOf(rt,m+1))!==-1;)l.push({type:7,index:r}),m+=rt.length-1}r++}}static createElement(e,i){let o=bt.createElement("template");return o.innerHTML=e,o}};function vt(t,e,i=t,o){if(e===at)return e;let n=o!==void 0?i._$Co?.[o]:i._$Cl,r=Ft(e)?void 0:e._$litDirective$;return n?.constructor!==r&&(n?._$AO?.(!1),r===void 0?n=void 0:(n=new r(t),n._$AT(t,i,o)),o!==void 0?(i._$Co??=[])[o]=n:i._$Cl=n),n!==void 0&&(e=vt(t,n._$AS(t,e.values),n,o)),e}var ue=class{constructor(e,i){this._$AV=[],this._$AN=void 0,this._$AD=e,this._$AM=i}get parentNode(){return this._$AM.parentNode}get _$AU(){return this._$AM._$AU}u(e){let{el:{content:i},parts:o}=this._$AD,n=(e?.creationScope??bt).importNode(i,!0);gt.currentNode=n;let r=gt.nextNode(),a=0,s=0,l=o[0];for(;l!==void 0;){if(a===l.index){let u;l.type===2?u=new Ot(r,r.nextSibling,this,e):l.type===1?u=new l.ctor(r,l.name,l.strings,this,e):l.type===6&&(u=new fe(r,this,e)),this._$AV.push(u),l=o[++s]}a!==l?.index&&(r=gt.nextNode(),a++)}return gt.currentNode=bt,n}p(e){let i=0;for(let o of this._$AV)o!==void 0&&(o.strings!==void 0?(o._$AI(e,o,i),i+=o.strings.length-2):o._$AI(e[i])),i++}},Ot=class t{get _$AU(){return this._$AM?._$AU??this._$Cv}constructor(e,i,o,n){this.type=2,this._$AH=O,this._$AN=void 0,this._$AA=e,this._$AB=i,this._$AM=o,this.options=n,this._$Cv=n?.isConnected??!0}get parentNode(){let e=this._$AA.parentNode,i=this._$AM;return i!==void 0&&e?.nodeType===11&&(e=i.parentNode),e}get startNode(){return this._$AA}get endNode(){return this._$AB}_$AI(e,i=this){e=vt(this,e,i),Ft(e)?e===O||e==null||e===""?(this._$AH!==O&&this._$AR(),this._$AH=O):e!==this._$AH&&e!==at&&this._(e):e._$litType$!==void 0?this.$(e):e.nodeType!==void 0?this.T(e):Li(e)?this.k(e):this._(e)}O(e){return this._$AA.parentNode.insertBefore(e,this._$AB)}T(e){this._$AH!==e&&(this._$AR(),this._$AH=this.O(e))}_(e){this._$AH!==O&&Ft(this._$AH)?this._$AA.nextSibling.data=e:this.T(bt.createTextNode(e)),this._$AH=e}$(e){let{values:i,_$litType$:o}=e,n=typeof o=="number"?this._$AC(e):(o.el===void 0&&(o.el=jt.createElement(Ni(o.h,o.h[0]),this.options)),o);if(this._$AH?._$AD===n)this._$AH.p(i);else{let r=new ue(n,this),a=r.u(this.options);r.p(i),this.T(a),this._$AH=r}}_$AC(e){let i=Ti.get(e.strings);return i===void 0&&Ti.set(e.strings,i=new jt(e)),i}k(e){Je(this._$AH)||(this._$AH=[],this._$AR());let i=this._$AH,o,n=0;for(let r of e)n===i.length?i.push(o=new t(this.O(Vt()),this.O(Vt()),this,this.options)):o=i[n],o._$AI(r),n++;n<i.length&&(this._$AR(o&&o._$AB.nextSibling,n),i.length=n)}_$AR(e=this._$AA.nextSibling,i){for(this._$AP?.(!1,!0,i);e!==this._$AB;){let o=ki(e).nextSibling;ki(e).remove(),e=o}}setConnected(e){this._$AM===void 0&&(this._$Cv=e,this._$AP?.(e))}},wt=class{get tagName(){return this.element.tagName}get _$AU(){return this._$AM._$AU}constructor(e,i,o,n,r){this.type=1,this._$AH=O,this._$AN=void 0,this.element=e,this.name=i,this._$AM=n,this.options=r,o.length>2||o[0]!==""||o[1]!==""?(this._$AH=Array(o.length-1).fill(new String),this.strings=o):this._$AH=O}_$AI(e,i=this,o,n){let r=this.strings,a=!1;if(r===void 0)e=vt(this,e,i,0),a=!Ft(e)||e!==this._$AH&&e!==at,a&&(this._$AH=e);else{let s=e,l,u;for(e=r[0],l=0;l<r.length-1;l++)u=vt(this,s[o+l],i,l),u===at&&(u=this._$AH[l]),a||=!Ft(u)||u!==this._$AH[l],u===O?e=O:e!==O&&(e+=(u??"")+r[l+1]),this._$AH[l]=u}a&&!n&&this.j(e)}j(e){e===O?this.element.removeAttribute(this.name):this.element.setAttribute(this.name,e??"")}},me=class extends wt{constructor(){super(...arguments),this.type=3}j(e){this.element[this.name]=e===O?void 0:e}},he=class extends wt{constructor(){super(...arguments),this.type=4}j(e){this.element.toggleAttribute(this.name,!!e&&e!==O)}},pe=class extends wt{constructor(e,i,o,n,r){super(e,i,o,n,r),this.type=5}_$AI(e,i=this){if((e=vt(this,e,i,0)??O)===at)return;let o=this._$AH,n=e===O&&o!==O||e.capture!==o.capture||e.once!==o.once||e.passive!==o.passive,r=e!==O&&(o===O||n);n&&this.element.removeEventListener(this.name,this,o),r&&this.element.addEventListener(this.name,this,e),this._$AH=e}handleEvent(e){typeof this._$AH=="function"?this._$AH.call(this.options?.host??this.element,e):this._$AH.handleEvent(e)}},fe=class{constructor(e,i,o){this.element=e,this.type=6,this._$AN=void 0,this._$AM=i,this.options=o}get _$AU(){return this._$AM._$AU}_$AI(e){vt(this,e)}},Ui={M:Qe,P:rt,A:Ze,C:1,L:Bi,R:ue,D:Li,V:vt,I:Ot,H:wt,N:he,U:pe,B:me,F:fe},un=Ge.litHtmlPolyfillSupport;un?.(jt,Ot),(Ge.litHtmlVersions??=[]).push("3.3.3");var Hi=(t,e,i)=>{let o=i?.renderBefore??e,n=o._$litPart$;if(n===void 0){let r=i?.renderBefore??null;o._$litPart$=n=new Ot(e.insertBefore(Vt(),r),r,void 0,i??{})}return n._$AI(t),n};var ei=globalThis,ut=class extends nt{constructor(){super(...arguments),this.renderOptions={host:this},this._$Do=void 0}createRenderRoot(){let e=super.createRenderRoot();return this.renderOptions.renderBefore??=e.firstChild,e}update(e){let i=this.render();this.hasUpdated||(this.renderOptions.isConnected=this.isConnected),super.update(e),this._$Do=Hi(i,this.renderRoot,this.renderOptions)}connectedCallback(){super.connectedCallback(),this._$Do?.setConnected(!0)}disconnectedCallback(){super.disconnectedCallback(),this._$Do?.setConnected(!1)}render(){return at}};ut._$litElement$=!0,ut.finalized=!0,ei.litElementHydrateSupport?.({LitElement:ut});var mn=ei.litElementPolyfillSupport;mn?.({LitElement:ut});(ei.litElementVersions??=[]).push("4.2.2");var qi=z`
  :host {
    --show-duration: var(--wa-transition-fast);
    --hide-duration: var(--wa-transition-fast);
    display: contents;
  }

  /* Pass through from dropdown to the popup */
  wa-popup {
    --show-duration: inherit;
    --hide-duration: inherit;
  }

  #menu {
    display: flex;
    flex-direction: column;
    width: max-content;
    margin: 0;
    padding: 0.25em;
    border: var(--wa-border-style) var(--wa-border-width-s) var(--wa-color-surface-border);
    border-radius: var(--wa-border-radius-m);
    background-color: var(--wa-color-surface-raised);
    box-shadow: var(--wa-shadow-m);
    color: var(--wa-color-text-normal);
    text-align: start;
    user-select: none;
    overflow: auto;
    overscroll-behavior: none;
    max-width: var(--auto-size-available-width) !important;
    max-height: var(--auto-size-available-height) !important;

    &.show {
      animation: show var(--show-duration) ease;
    }

    &.hide {
      animation: show var(--hide-duration) ease reverse;
    }

    ::slotted(h1),
    ::slotted(h2),
    ::slotted(h3),
    ::slotted(h4),
    ::slotted(h5),
    ::slotted(h6) {
      display: block !important;
      margin: 0.25em 0 !important;
      padding: 0.25em 0.75em !important;
      color: var(--wa-color-text-quiet);
      font-family: var(--wa-font-family-body) !important;
      font-weight: var(--wa-font-weight-semibold) !important;
      font-size: var(--wa-font-size-smaller) !important;
    }

    ::slotted(wa-divider) {
      --spacing: 0.25em; /* Component-specific, left as-is */
    }
  }

  wa-popup[data-current-placement^='top'] #menu {
    transform-origin: bottom;
  }

  wa-popup[data-current-placement^='bottom'] #menu {
    transform-origin: top;
  }

  wa-popup[data-current-placement^='left'] #menu {
    transform-origin: right;
  }

  wa-popup[data-current-placement^='right'] #menu {
    transform-origin: left;
  }

  wa-popup[data-current-placement='left-start'] #menu {
    transform-origin: right top;
  }

  wa-popup[data-current-placement='left-end'] #menu {
    transform-origin: right bottom;
  }

  wa-popup[data-current-placement='right-start'] #menu {
    transform-origin: left top;
  }

  wa-popup[data-current-placement='right-end'] #menu {
    transform-origin: left bottom;
  }

  @keyframes show {
    from {
      scale: 0.9;
      opacity: 0;
    }
    to {
      scale: 1;
      opacity: 1;
    }
  }
`;var ge=class extends Event{constructor(){super("wa-show",{bubbles:!0,cancelable:!0,composed:!0})}};var be=class extends Event{constructor(t,{cancelable:e=!0}={}){super("wa-hide",{bubbles:!0,cancelable:e,composed:!0}),this.detail=t}};var ve=class extends Event{constructor(){super("wa-after-hide",{bubbles:!0,cancelable:!1,composed:!0})}};var we=class extends Event{constructor(){super("wa-after-show",{bubbles:!0,cancelable:!1,composed:!0})}};var yt=[];function ye(t){Tt(t),yt.push(t)}function Tt(t){for(let e=yt.length-1;e>=0;e--)if(yt[e]===t){yt.splice(e,1);break}}function Xt(t){return yt.length>0&&yt[yt.length-1]===t}var Wi="useandom-26T198340PX75pxJACKVERYMINDBUSHWOLF_GQZbfghjklqvwyzrict";var Vi=(t=21)=>{let e="",i=crypto.getRandomValues(new Uint8Array(t|=0));for(;t--;)e+=Wi[i[t]&63];return e};function Fi(t=""){return`${t}${Vi()}`}var ji={small:"s",medium:"m",large:"l"},Xi=new Set;function Lt(t,e){e in ji&&!Xi.has(`${t}:${e}`)&&(Xi.add(`${t}:${e}`),console.warn(`[${t}] size="${e}" is deprecated. Use size="${ji[e]}" instead. The long-form value will be removed in the next major version.`))}var xe=z`
  :host([size='xs']) {
    font-size: var(--wa-font-size-xs);
  }

  :host([size='s']),
  :host([size='small']) {
    font-size: var(--wa-font-size-s);
  }

  :host([size='m']),
  :host([size='medium']) {
    font-size: var(--wa-font-size-m);
  }

  :host([size='l']),
  :host([size='large']) {
    font-size: var(--wa-font-size-l);
  }

  :host([size='xl']) {
    font-size: var(--wa-font-size-xl);
  }
`;async function Y(t,e){t.getAnimations(),t.classList.add(e),await new Promise(o=>requestAnimationFrame(()=>o()));let i=[];for(let o of t.getAnimations())o instanceof CSSAnimation&&o.effect?.getComputedTiming().endTime!==1/0&&i.push(o.finished);await Promise.allSettled(i),t.classList.remove(e)}function U(t,e){let i={waitUntilFirstUpdate:!1,...e};return(o,n)=>{let{update:r}=o,a=Array.isArray(t)?t:[t];o.update=function(s){a.forEach(l=>{let u=l;if(s.has(u)){let c=s.get(u),m=this[u];c!==m&&(!i.waitUntilFirstUpdate||this.hasUpdated)&&this[n](c,m)}}),r.call(this,s)}}}var Yi={$code:"en",$name:"English",$dir:"ltr",alignCenter:"Align center",alignEnd:"Align end",alignJustify:"Justify",alignment:"Alignment",alignStart:"Align start",allTagsRemoved:"All tags removed",alternativeText:"Alternative text",am:"AM",apply:"Apply",autosizeColumn:"Autosize column",blockquote:"Blockquote",bold:"Bold",bulletList:"Bulleted list",caption:"Caption",captions:"Captions",carousel:"Carousel",cell:"Cell",chooseDate:"Choose date",chooseDecade:"Choose decade",chooseMonth:"Choose month",chooseTime:"Choose time",chooseYear:"Choose year",clearEntry:"Clear entry",clearFilter:"Clear filter",clearFormatting:"Clear formatting",clearSort:"Clear sort",close:"Close",closeCalendar:"Close calendar",closeTimeInput:"Close time picker",code:"Code",codeBlock:"Code block",collapseRow:"Collapse row",colorBlue:"Blue",colorGray:"Gray",colorGreen:"Green",colorOrange:"Orange",colorPink:"Pink",colorPurple:"Purple",colorRed:"Red",colorYellow:"Yellow",column:"Column",columnMenu:"Column options",columnMovedToPosition:(t,e,i)=>`${t} moved to position ${e} of ${i}`,columns:"Columns",compactPageXOfY:(t,e)=>`${t} of ${e}`,completed:"Completed",copied:"Copied",copy:"Copy",createOption:t=>`Create "${t}"`,currentlyPlaying:"currently playing",currentValue:"Current value",date:"Date",datePickerKeyboardHelp:"Use arrow keys to change values; press Alt+Down Arrow to open the calendar.",day:"Day",dayPeriod:"AM/PM",decrement:"Decrement",deleteColumn:"Delete column",deleteRow:"Delete row",deleteTable:"Delete table",deselectAllRows:"Deselect all rows",disabled:"Disabled",dropFileHere:"Drop file here or click to browse",dropFilesHere:"Drop files here or click to browse",editEmbed:"Edit embed",editImage:"Edit image",editLink:"Edit link",embed:"Embed",embedPlaceholder:"Paste a URL or embed code",embedRemoved:"Embed removed",embedUrl:"Embed URL",empty:"Empty",endDate:"End date",enterAtLeastNumCharacters:t=>`Enter at least ${t} characters`,enterFullscreen:"Enter fullscreen",enterUpToNumCharacters:t=>`Enter up to ${t} characters`,error:"Error",exitFullscreen:"Exit fullscreen",expandRow:"Expand row",filterByColumn:t=>`Filter by ${t}`,filterFrom:"From",filterMax:"Max",filterMin:"Min",filterTo:"To",firstPage:"First page",formatMenu:"More formatting",formatting:"Formatting",goToSlide:(t,e)=>`Go to slide ${t} of ${e}`,heading:"Heading",headingLevel:t=>`Heading ${t}`,hideColumn:"Hide column",hidePassword:"Hide password",highlight:"Highlight",highlightColor:"Highlight color",horizontalRule:"Horizontal rule",hour:"Hour",image:"Image",imageRemoved:"Image removed",imageUrl:"Image URL",incompleteDate:"Enter a valid date.",increment:"Increment",indent:"Indent",inlineWithText:"In line with text",insertColumnAfter:"Insert column after",insertColumnBefore:"Insert column before",insertEmbed:"Insert embed",insertImage:"Insert image",insertLink:"Insert link",insertRowAbove:"Insert row above",insertRowBelow:"Insert row below",insertTable:"Insert table",insertTableOfSize:(t,e)=>`Insert ${t} by ${e} table`,italic:"Italic",jumpBackwardX:t=>`Jump back ${t} pages`,jumpForwardX:t=>`Jump forward ${t} pages`,keyAlt:"Alt",keyCtrl:"Ctrl",keyShift:"Shift",lastPage:"Last page",lightbox:"Lightbox",link:"Link",linkRemoved:"Link removed",linkUrl:"Link URL",lists:"Lists",loading:"Loading",locked:"Locked",mediaLoadError:"Unable to load media",mergeCells:"Merge cells",minute:"Minute",month:"Month",moreOptions:"More Options",moveColumnAfter:"Move column after",moveColumnBefore:"Move column before",moveRowDown:"Move row down",moveRowUp:"Move row up",mute:"Mute",nextDecade:"Next decade",nextMonth:"Next month",nextPage:"Next page",nextSlide:"Next slide",nextVideo:"Next Video",nextYear:"Next year",noColor:"No color",noData:"No data",noOptions:"No options",noResults:"No matching results",noSuggestions:"No suggestions",notCompleted:"Not completed",now:"Now",numCharacters:t=>t===1?"1 character":`${t} characters`,numCharactersRemaining:t=>t===1?"1 character remaining":`${t} characters remaining`,numOptionsAvailable:t=>t===0?"No options available":t===1?"1 option available":`${t} options available`,numOptionsSelected:t=>t===0?"No options selected":t===1?"1 option selected":`${t} options selected`,numRowsCopied:t=>t===1?"1 row copied":`${t} rows copied`,numRowsSelected:t=>t===1?"1 row selected":`${t} rows selected`,openInNewTab:"Open in new tab",openLink:"Open link",optionPosition:(t,e,i)=>`${t}, ${e} of ${i}`,optionsLoadError:"Options could not be loaded",orderedList:"Numbered list",outdent:"Outdent",pageXOfY:(t,e)=>`Page ${t} of ${e}`,pagination:"Pagination",paragraph:"Paragraph",pasteAsPlainText:"Paste as plain text",pause:"Pause",pauseAnimation:"Pause animation",pictureInPicture:"Picture in picture",pinLeft:"Pin left",pinRight:"Pin right",play:"Play",playAnimation:"Play animation",playbackSpeed:"Playback speed",playlist:"Playlist",pm:"PM",previousDecade:"Previous decade",previousMonth:"Previous month",previousPage:"Previous page",previousSlide:"Previous slide",previousVideo:"Previous video",previousYear:"Previous year",progress:"Progress",rangeTooLong:t=>t===1?"Select a range no longer than 1 day":`Select a range no longer than ${t} days`,rangeTooShort:t=>t===1?"Select a range at least 1 day long":`Select a range at least ${t} days long`,readonly:"Read-only",redo:"Redo",remove:"Remove",removeLink:"Remove link",resetColumns:"Reset columns",resetColumnWidths:"Reset column widths",resize:"Resize",resizeColumn:"Resize column",row:"Row",rowsAndColumns:(t,e)=>`${t} rows, ${e} columns`,rowsPerPage:"Rows per page",scrollableRegion:"Scrollable region",scrollToEnd:"Scroll to end",scrollToStart:"Scroll to start",search:"Search",second:"Second",seek:"Seek",seekProgress:(t,e)=>`${t} of ${e}`,selectAColorFromTheScreen:"Select a color from the screen",selectAllRows:"Select all rows",selectCell:"Select cell",selectColumn:"Select column",selected:"Selected",selectedDateLabel:t=>`Selected: ${t}`,selectedRangeLabel:t=>`Selected range: ${t}`,selectGroup:"Select group",selectionCleared:"Selection cleared",selectRow:"Select row",selectTable:"Select table",showingNofMRows:(t,e)=>`Showing ${t} of ${e} rows`,showingXtoYofZ:(t,e,i)=>`${t}–${e} of ${i}`,showPassword:"Show password",slideNum:t=>`Slide ${t}`,sortAscending:"Sort ascending",sortColumn:"Sort column",sortDescending:"Sort descending",splitCell:"Split cell",startDate:"Start date",steps:"Steps",stepXOfY:(t,e)=>`Step ${t} of ${e}`,strikethrough:"Strikethrough",subscript:"Subscript",suggestions:"Suggestions",suggestionsAvailable:t=>t===1?"1 suggestion available":`${t} suggestions available`,suggestionsLoadError:"Suggestions could not be loaded",superscript:"Superscript",tableInserted:"Table inserted",tableOptions:"Table options",tableSize:"Table size",tagAdded:t=>`${t} added`,tagAlreadyAdded:t=>`${t} is already added`,tagInputKeyboardHelp:"Press Backspace or Delete to remove this tag.",tagRemoved:t=>`${t} removed`,textColor:"Text color",textStyle:"Text style",time:"Time",timeInputKeyboardHelp:"Use arrow keys to change values; press Alt+Down Arrow to open the time picker.",title:"Title",today:"Today",toggleColorFormat:"Toggle color format",toggleHeaderColumn:"Header column",toggleHeaderRow:"Header row",tooFewTags:t=>t===1?"Add at least 1 tag":`Add at least ${t} tags`,tooManyTags:t=>t===1?"Add no more than 1 tag":`Add no more than ${t} tags`,underline:"Underline",undo:"Undo",unmute:"Unmute",unpin:"Unpin",unpinColumn:"Unpin column",url:"URL",videoPlayer:"Video player",volume:"Volume",wrapTextEnd:"Image at end, text wraps",wrapTextStart:"Image at start, text wraps",year:"Year",zoomIn:"Zoom in",zoomOut:"Zoom out"};pt(Yi);var Ki=Yi;var Q=class extends re{lang(){return this.host.didSSR&&!this.host.hasUpdated?this.host.lang||"en":super.lang()}};pt(Ki);var hn=Object.defineProperty,pn=Object.getOwnPropertyDescriptor,Gi=t=>{throw TypeError(t)},d=(t,e,i,o)=>{for(var n=o>1?void 0:o?pn(e,i):e,r=t.length-1,a;r>=0;r--)(a=t[r])&&(n=(o?a(e,i,n):a(n))||n);return o&&n&&hn(e,i,n),n},Qi=(t,e,i)=>e.has(t)||Gi("Cannot "+i),Zi=(t,e,i)=>(Qi(t,e,"read from private field"),i?i.call(t):e.get(t)),Ji=(t,e,i)=>e.has(t)?Gi("Cannot add the same private member more than once"):e instanceof WeakSet?e.add(t):e.set(t,i),to=(t,e,i,o)=>(Qi(t,e,"write to private field"),o?o.call(t,i):e.set(t,i),i);var H=t=>(e,i)=>{i!==void 0?i.addInitializer(()=>{customElements.define(t,e)}):customElements.define(t,e)};var fn={attribute:!0,type:String,converter:qt,reflect:!1,hasChanged:ce},gn=(t=fn,e,i)=>{let{kind:o,metadata:n}=i,r=globalThis.litPropertyMetadata.get(n);if(r===void 0&&globalThis.litPropertyMetadata.set(n,r=new Map),o==="setter"&&((t=Object.create(t)).wrapped=!0),r.set(i.name,t),o==="accessor"){let{name:a}=i;return{set(s){let l=e.get.call(this);e.set.call(this,s),this.requestUpdate(a,l,t,!0,s)},init(s){return s!==void 0&&this.C(a,void 0,t,s),s}}}if(o==="setter"){let{name:a}=i;return function(s){let l=this[a];e.call(this,s),this.requestUpdate(a,l,t,!0,s)}}throw Error("Unsupported decorator location: "+o)};function h(t){return(e,i)=>typeof i=="object"?gn(t,e,i):((o,n,r)=>{let a=n.hasOwnProperty(r);return n.constructor.createProperty(r,o),a?Object.getOwnPropertyDescriptor(n,r):void 0})(t,e,i)}function xt(t){return h({...t,state:!0,attribute:!1})}var St=(t,e,i)=>(i.configurable=!0,i.enumerable=!0,Reflect.decorate&&typeof e!="object"&&Object.defineProperty(t,e,i),i);function N(t,e){return(i,o,n)=>{let r=a=>a.renderRoot?.querySelector(t)??null;if(e){let{get:a,set:s}=typeof o=="object"?i:n??(()=>{let l=Symbol();return{get(){return this[l]},set(u){this[l]=u}}})();return St(i,o,{get(){let l=a.call(this);return l===void 0&&(l=r(this),(l!==null||this.hasUpdated)&&s.call(this,l)),l}})}return St(i,o,{get(){return r(this)}})}}var bn=z`
  :host {
    box-sizing: border-box;
  }

  :host *,
  :host *::before,
  :host *::after {
    box-sizing: inherit;
  }

  [hidden],
  :host([hidden]) {
    display: none !important;
  }
`,vn=/;\s+$/;function wn(t){return t.replace(/[A-Z]/g,e=>`-${e.toLowerCase()}`)}function eo(t){let{property:e,value:i,element:o}=t;if(i){let n=o.getAttribute("style")||"";n&&(n.match(vn)||(n+=";"),n+=" ");let r=`${e}: ${i}`;return n.includes(r)?void 0:`${n}${r};`}return null}var Se,I=class extends ut{constructor(){super(),Ji(this,Se,!1),this.initialReflectedProperties=new Map,this.didSSR=!!this.shadowRoot,this.customStates={set:(e,i)=>{if(this.internals?.states)try{i?this.internals.states.add(e):this.internals.states.delete(e)}catch(o){if(String(o).includes("must start with '--'"))console.error("Your browser implements an outdated version of CustomStateSet. Consider using a polyfill");else throw o}},has:e=>{if(!this.internals?.states)return!1;try{return this.internals.states.has(e)}catch{return!1}}};try{this.internals=this.attachInternals()}catch{console.error("Element internals are not supported in your browser. Consider using a polyfill")}this.customStates.set("wa-defined",!0);let t=this.constructor;for(let[e,i]of t.elementProperties)i.default==="inherit"&&i.initial!==void 0&&typeof e=="string"&&this.customStates.set(`initial-${e}-${i.initial}`,!0)}static get styles(){let t=Array.isArray(this.css)?this.css:this.css?[this.css]:[];return[bn,...t]}connectedCallback(){super.connectedCallback(),this.didSSR||this.shadowRoot?.prepend(document.createComment(` Web Awesome: https://webawesome.com/docs/components/${this.localName.replace("wa-","")} `)),this.didSSR&&this.updateComplete.then(()=>{this.shadowRoot?.prepend(document.createComment(` Web Awesome: https://webawesome.com/docs/components/${this.localName.replace("wa-","")} `))})}attributeChangedCallback(t,e,i){Zi(this,Se)||(this.constructor.elementProperties.forEach((o,n)=>{o.reflect&&this[n]!=null&&this.initialReflectedProperties.set(n,this[n])}),to(this,Se,!0)),super.attributeChangedCallback(t,e,i)}willUpdate(t){super.willUpdate(t),this.initialReflectedProperties.forEach((e,i)=>{t.has(i)&&this[i]==null&&(this[i]=e)})}firstUpdated(t){super.firstUpdated(t),this.didSSR&&this.shadowRoot?.querySelectorAll("slot").forEach(e=>{e.dispatchEvent(new Event("slotchange",{bubbles:!0,composed:!1,cancelable:!1}))})}update(t){try{super.update(t)}catch(e){if(this.didSSR&&!this.hasUpdated){let i=new Event("lit-hydration-error",{bubbles:!0,composed:!0,cancelable:!1});i.error=e,this.dispatchEvent(i)}throw e}}setStyle(t,e){if(!this.style){let i=eo({property:wn(t),value:e,element:this});i&&this.setAttribute("style",i);return}this.style[t]=e}setStyleProperty(t,e){if(!this.style){let i=eo({property:t,value:e,element:this});i&&this.setAttribute("style",i);return}this.style.setProperty(t,e)}relayNativeEvent(t,e){t.stopImmediatePropagation(),this.dispatchEvent(new t.constructor(t.type,{...t,...e}))}};Se=new WeakMap;d([h()],I.prototype,"dir",2);d([h()],I.prototype,"lang",2);d([h({type:Boolean,reflect:!0,attribute:"did-ssr"})],I.prototype,"didSSR",2);var lt=Math.min,Z=Math.max,Kt=Math.round,Gt=Math.floor,ct=t=>({x:t,y:t}),yn={left:"right",right:"left",bottom:"top",top:"bottom"};function Qt(t,e,i){return Z(t,lt(e,i))}function Et(t,e){return typeof t=="function"?t(e):t}function At(t){return t.split("-")[0]}function Ct(t){return t.split("-")[1]}function ii(t){return t==="x"?"y":"x"}function Zt(t){return t==="y"?"height":"width"}function K(t){let e=t[0];return e==="t"||e==="b"?"y":"x"}function Ae(t){return ii(K(t))}function io(t,e,i){i===void 0&&(i=!1);let o=Ct(t),n=Ae(t),r=Zt(n),a=n==="x"?o===(i?"end":"start")?"right":"left":o==="start"?"bottom":"top";return e.reference[r]>e.floating[r]&&(a=Yt(a)),[a,Yt(a)]}function oo(t){let e=Yt(t);return[Ee(t),e,Ee(e)]}function Ee(t){return t.includes("start")?t.replace("start","end"):t.replace("end","start")}function xn(t,e,i){return K(t)==="y"?e!==!!i?["left","right"]:["right","left"]:e?["top","bottom"]:["bottom","top"]}function no(t,e,i,o){let n=Ct(t),r=xn(t,i==="start",o);return n&&(r=r.map(a=>a+"-"+n),e&&(r=r.concat(r.map(Ee)))),r}function Yt(t){let e=At(t);return yn[e]+t.slice(e.length)}function Sn(t){var e,i,o,n;return{top:(e=t.top)!=null?e:0,right:(i=t.right)!=null?i:0,bottom:(o=t.bottom)!=null?o:0,left:(n=t.left)!=null?n:0}}function oi(t){return typeof t!="number"?Sn(t):{top:t,right:t,bottom:t,left:t}}function $t(t){let{x:e,y:i,width:o,height:n}=t;return{width:o,height:n,top:i,left:e,right:e+o,bottom:i+n,x:e,y:i}}function ro(t,e,i){let{reference:o,floating:n}=t,r=K(e),a=Ae(e),s=Zt(r),l=Zt(a),u=At(e),c=Ct(e),m=o[l]/2-n[l]/2;return{[r]:u==="top"||u==="left"?o[r]-n[s]:o[r]+o[s],[a]:o[a]+o[l]/2-n[l]/2+(c?m*(c==="end"?1:-1)*(i&&r==="y"?-1:1):0)}}async function ao(t,e){var i;e===void 0&&(e={});let{x:o,y:n,platform:r,rects:a,elements:s,strategy:l}=t,{boundary:u="clippingAncestors",rootBoundary:c="viewport",elementContext:m="floating",altBoundary:p=!1,padding:f=0}=Et(e,t),g=oi(f),w=s[p?m==="floating"?"reference":"floating":m],A=$t(await r.getClippingRect({element:(i=await(r.isElement==null?void 0:r.isElement(w)))==null||i?w:w.contextElement||await(r.getDocumentElement==null?void 0:r.getDocumentElement(s.floating)),boundary:u,rootBoundary:c,strategy:l})),y=m==="floating"?{x:o,y:n,width:a.floating.width,height:a.floating.height}:a.reference,C=await(r.getOffsetParent==null?void 0:r.getOffsetParent(s.floating)),x=$t(r.convertOffsetParentRelativeRectToViewportRelativeRect?await r.convertOffsetParentRelativeRectToViewportRelativeRect({elements:s,rect:y,offsetParent:C,strategy:l}):y),$=y.width?x.width/y.width:0,S=y.height?x.height/y.height:0,k=await(r.isElement==null?void 0:r.isElement(C))&&await(r.getScale==null?void 0:r.getScale(C))||{x:$||S||1,y:S||$||1};return{top:(A.top-x.top+g.top)/k.y,bottom:(x.bottom-A.bottom+g.bottom)/k.y,left:(A.left-x.left+g.left)/k.x,right:(x.right-A.right+g.right)/k.x}}var En=50,so=async(t,e,i)=>{let{placement:o="bottom",strategy:n="absolute",middleware:r=[],platform:a}=i,s=a.detectOverflow?a:{...a,detectOverflow:ao},l=await(a.isRTL==null?void 0:a.isRTL(e)),u=await a.getElementRects({reference:t,floating:e,strategy:n}),{x:c,y:m}=ro(u,o,l),p=o,f=0,g={};for(let b=0;b<r.length;b++){let w=r[b];if(!w)continue;let{name:A,fn:y}=w,{x:C,y:x,data:$,reset:S}=await y({x:c,y:m,initialPlacement:o,placement:p,strategy:n,middlewareData:g,rects:u,platform:s,elements:{reference:t,floating:e}});c=C??c,m=x??m,g[A]={...g[A],...$},S&&f<En&&(f++,typeof S=="object"&&(S.placement&&(p=S.placement),S.rects&&(u=S.rects===!0?await a.getElementRects({reference:t,floating:e,strategy:n}):S.rects),{x:c,y:m}=ro(u,p,l)),b=-1)}return{x:c,y:m,placement:p,strategy:n,middlewareData:g}},lo=t=>({name:"arrow",options:t,async fn(e){let{placement:i,rects:o,platform:n,elements:r,middlewareData:a}=e,{element:s,padding:l=0}=Et(t,e)||{};if(s==null)return{};let u=oi(l),c=Ae(i),m=Zt(c),p=await n.getDimensions(s),f=c==="y",g=f?"top":"left",b=f?"bottom":"right",w=f?"clientHeight":"clientWidth",A=o.reference[m]+o.reference[c]-e[c]-o.floating[m],y=e[c]-o.reference[c],C=await(n.getOffsetParent==null?void 0:n.getOffsetParent(s)),x=C?C[w]:0;(!x||!await(n.isElement==null?void 0:n.isElement(C)))&&(x=r.floating[w]||o.floating[m]);let $=A/2-y/2,S=x/2-p[m]/2-1,k=lt(u[g],S),D=lt(u[b],S),W=x-p[m]-D,R=x/2-p[m]/2+$,et=Qt(k,R,W),it=!a.arrow&&Ct(i)!=null&&R!==et&&o.reference[m]/2-(R<k?k:D)-p[m]/2<0,zt=it?R<k?R-k:R-W:0;return{[c]:e[c]+zt,data:{[c]:et,centerOffset:R-et-zt,...it&&{alignmentOffset:zt}},reset:it}}});var co=function(t){return t===void 0&&(t={}),{name:"flip",options:t,async fn(e){var i,o;let{placement:n,middlewareData:r,rects:a,initialPlacement:s,platform:l,elements:u}=e,{mainAxis:c=!0,crossAxis:m=!0,fallbackPlacements:p,fallbackStrategy:f="bestFit",fallbackAxisSideDirection:g="none",flipAlignment:b=!0,...w}=Et(t,e);if((i=r.arrow)!=null&&i.alignmentOffset)return{};let A=At(n),y=K(s),C=At(s)===s,x=await(l.isRTL==null?void 0:l.isRTL(u.floating)),$=p||(C||!b?[Yt(s)]:oo(s)),S=g!=="none";!p&&S&&$.push(...no(s,b,g,x));let k=[s,...$],D=await l.detectOverflow(e,w),W=[],R=((o=r.flip)==null?void 0:o.overflows)||[];if(c&&W.push(D[A]),m){let ht=io(n,a,x);W.push(D[ht[0]],D[ht[1]])}if(R=[...R,{placement:n,overflows:W}],!W.every(ht=>ht<=0)){var et,it;let ht=(((et=r.flip)==null?void 0:et.index)||0)+1,We=k[ht];if(We&&(!(m==="alignment"?y!==K(We):!1)||R.every(X=>K(X.placement)===y?X.overflows[0]>0:!0)))return{data:{index:ht,overflows:R},reset:{placement:We}};let Nt=(it=R.filter(j=>j.overflows[0]<=0).sort((j,X)=>j.overflows[1]-X.overflows[1])[0])==null?void 0:it.placement;if(!Nt)if(f==="bestFit"){var zt;Nt=(zt=R.filter(j=>{let X=K(j.placement);return!S||X===y||X==="y"}).map(j=>[j.placement,j.overflows.reduce((X,vi)=>X+(vi>0?vi:0),0)]).sort((j,X)=>j[1]-X[1])[0])==null?void 0:zt[0]}else f==="initialPlacement"&&(Nt=s);if(n!==Nt)return{reset:{placement:Nt}}}return{}}}};var An=new Set(["left","top"]);async function Cn(t,e){let{placement:i,platform:o,elements:n}=t,r=await(o.isRTL==null?void 0:o.isRTL(n.floating)),a=At(i),s=Ct(i),l=K(i)==="y",u=An.has(a)?-1:1,c=r&&l?-1:1,m=Et(e,t),p,f=0,g;return typeof m=="number"?p=m:(p=m.mainAxis||0,f=m.crossAxis||0,g=m.alignmentAxis),s&&typeof g=="number"&&(f=s==="end"?g*-1:g),l?{x:f*c,y:p*u}:{x:p*u,y:f*c}}var uo=function(t){return t===void 0&&(t=0),{name:"offset",options:t,async fn(e){var i,o;let{x:n,y:r,placement:a,middlewareData:s}=e,l=await Cn(e,t);return a===((i=s.offset)==null?void 0:i.placement)&&(o=s.arrow)!=null&&o.alignmentOffset?{}:{x:n+l.x,y:r+l.y,data:{...l,placement:a}}}}},mo=function(t){return t===void 0&&(t={}),{name:"shift",options:t,async fn(e){let{x:i,y:o,placement:n,platform:r}=e,{mainAxis:a=!0,crossAxis:s=!1,limiter:l={fn:A=>{let{x:y,y:C}=A;return{x:y,y:C}}},...u}=Et(t,e),c=await r.detectOverflow(e,u),m=K(n),p=ii(m),f=e[p],g=e[m],b=(A,y)=>Qt(y+c[A==="y"?"top":"left"],y,y-c[A==="y"?"bottom":"right"]);a&&(f=b(p,f)),s&&(g=b(m,g));let w=l.fn({...e,[p]:f,[m]:g});return{...w,data:{x:w.x-i,y:w.y-o,enabled:{[p]:a,[m]:s}}}}}};var ho=function(t){return t===void 0&&(t={}),{name:"size",options:t,async fn(e){let{placement:i,rects:o,platform:n,elements:r}=e,{apply:a=()=>{},...s}=Et(t,e),l=await n.detectOverflow(e,s),u=At(i),c=Ct(i),m=K(i)==="y",{width:p,height:f}=o.floating,g,b;m?(g=u,b=c===(await(n.isRTL==null?void 0:n.isRTL(r.floating))?"start":"end")?"left":"right"):(b=u,g=c==="end"?"top":"bottom");let w=f-l.top-l.bottom,A=p-l.left-l.right,y=lt(f-l[g],w),C=lt(p-l[b],A),x=e.middlewareData.shift,$=!x,S=y,k=C;x!=null&&x.enabled.x&&(k=A),x!=null&&x.enabled.y&&(S=w),$&&!c&&(m?k=p-2*Z(l.left,l.right):S=f-2*Z(l.top,l.bottom)),await a({...e,availableWidth:k,availableHeight:S});let D=await n.getDimensions(r.floating);return p!==D.width||f!==D.height?{reset:{rects:!0}}:{}}}};function Ce(){return typeof window<"u"}function Dt(t){return fo(t)?(t.nodeName||"").toLowerCase():"#document"}function B(t){var e;return(t==null||(e=t.ownerDocument)==null?void 0:e.defaultView)||window}function G(t){var e;return(e=(fo(t)?t.ownerDocument:t.document)||window.document)==null?void 0:e.documentElement}function fo(t){return Ce()?t instanceof Node||t instanceof B(t).Node:!1}function q(t){return Ce()?t instanceof Element||t instanceof B(t).Element:!1}function dt(t){return Ce()?t instanceof HTMLElement||t instanceof B(t).HTMLElement:!1}function po(t){return!Ce()||typeof ShadowRoot>"u"?!1:t instanceof ShadowRoot||t instanceof B(t).ShadowRoot}function Jt(t){let{overflow:e,overflowX:i,overflowY:o,display:n}=V(t);return/auto|scroll|overlay|hidden|clip/.test(e+o+i)&&n!=="inline"&&n!=="contents"}function go(t){return/^(table|td|th)$/.test(Dt(t))}var ni=[":popover-open",":modal"];function te(t){if(typeof t.matches!="function")return!1;for(let e=0;e<ni.length;)try{if(t.matches(ni[e]))return!0;e++}catch{ni.splice(e,1)}return!1}var $n=/transform|translate|scale|rotate|perspective|filter/,kn=/paint|layout|strict|content/,kt=t=>!!t&&t!=="none",ri;function It(t){let e=q(t)?V(t):t;return kt(e.transform)||kt(e.translate)||kt(e.scale)||kt(e.rotate)||kt(e.perspective)||!$e()&&(kt(e.backdropFilter)||kt(e.filter))||$n.test(e.willChange||"")||kn.test(e.contain||"")}function bo(t){let e=mt(t);for(;dt(e)&&!_t(e);){if(It(e))return e;if(te(e))return null;e=mt(e)}return null}function $e(){return ri==null&&(ri=typeof CSS<"u"&&CSS.supports&&CSS.supports("-webkit-backdrop-filter","none")),ri}function _t(t){return/^(html|body|#document)$/.test(Dt(t))}function V(t){return B(t).getComputedStyle(t)}function ke(t){return q(t)?{scrollLeft:t.scrollLeft,scrollTop:t.scrollTop}:{scrollLeft:t.scrollX,scrollTop:t.scrollY}}function mt(t){if(Dt(t)==="html")return t;let e=t.assignedSlot||t.parentNode||po(t)&&t.host||G(t);return po(e)?e.host:e}function vo(t){let e=mt(t);return _t(e)?(t.ownerDocument||t).body||G(t):dt(e)&&Jt(e)?e:vo(e)}function J(t,e,i){var o;e===void 0&&(e=[]),i===void 0&&(i=!0);let n=vo(t),r=n===((o=t.ownerDocument)==null?void 0:o.body)||n===G(t),a=B(n);if(r){let s=_e(a);return e.concat(a,a.visualViewport||[],n&&Jt(n)?n:[],s&&i?J(s):[])}else return e.concat(n,J(n,[],i))}function _e(t){return t.parent&&Object.getPrototypeOf(t.parent)?t.frameElement:null}function xo(t){let e=V(t),i=parseFloat(e.width)||0,o=parseFloat(e.height)||0,n=dt(t),r=n?t.offsetWidth:i,a=n?t.offsetHeight:o,s=Kt(i)!==r||Kt(o)!==a;return s&&(i=r,o=a),{width:i,height:o,$:s}}function si(t){return q(t)?t:t.contextElement}function ee(t){let e=si(t);if(!dt(e))return ct(1);let i=e.getBoundingClientRect(),{width:o,height:n,$:r}=xo(e),a=(r?Kt(i.width):i.width)/o,s=(r?Kt(i.height):i.height)/n;return{x:a&&Number.isFinite(a)?a:1,y:s&&Number.isFinite(s)?s:1}}var _n=ct(0);function So(t){let e=B(t);return!$e()||!e.visualViewport?_n:{x:e.visualViewport.offsetLeft,y:e.visualViewport.offsetTop}}function Pn(t,e,i){return e===void 0&&(e=!1),!!i&&e&&i===B(t)}function ie(t,e,i,o){e===void 0&&(e=!1),i===void 0&&(i=!1);let n=t.getBoundingClientRect(),r=si(t),a=e&&(!o||q(o))?ee(o||t):ct(1),s=Pn(r,i,o)?So(r):ct(0),l=(n.left+s.x)/a.x,u=(n.top+s.y)/a.y,c=n.width/a.x,m=n.height/a.y;if(r&&o){let p=B(r),f=q(o)?B(o):o,g=p,b=_e(g);for(;b&&f!==g;){let w=ee(b),A=b.getBoundingClientRect(),y=V(b),C=A.left+(b.clientLeft+parseFloat(y.paddingLeft))*w.x,x=A.top+(b.clientTop+parseFloat(y.paddingTop))*w.y;l*=w.x,u*=w.y,c*=w.x,m*=w.y,l+=C,u+=x,g=B(b),b=_e(g)}}return $t({width:c,height:m,x:l,y:u})}function Pe(t){return t.currentCSSZoom||1}function ze(t,e){return e===void 0&&(e=t.getBoundingClientRect()),e.left+t.scrollLeft}function Eo(t,e){let i=t.getBoundingClientRect(),o=i.left+e.scrollLeft-ze(t,i),n=i.top+e.scrollTop;return{x:o,y:n}}function zn(t){let{elements:e,rect:i,offsetParent:o,strategy:n}=t,r=n==="fixed",a=G(o);if(o===a)return i;let s={scrollLeft:0,scrollTop:0},l=ct(1),u=0,c=0,m=dt(o);if((m||!r)&&((Dt(o)!=="body"||Jt(a))&&(s=ke(o)),m)){let f=ie(o);l=ee(o),u=f.x+o.clientLeft*l.x,c=f.y+o.clientTop*l.y}let p=!m&&!r?Eo(a,s):ct(0);return!q(o)&&e&&(l=ct(Pe(e.floating))),{width:i.width*l.x,height:i.height*l.y,x:i.x*l.x-s.scrollLeft*(m?l.x:1)+u+p.x,y:i.y*l.y-s.scrollTop*(m?l.y:1)+c+p.y}}function Rn(t){return t.getClientRects?Array.from(t.getClientRects()):[]}function On(t){let e=ke(t),i=t.ownerDocument.body||t,o=Z(t.scrollWidth,t.clientWidth,i.scrollWidth,i.clientWidth),n=Z(t.scrollHeight,t.clientHeight,i.scrollHeight,i.clientHeight),r=-e.scrollLeft+ze(t),a=-e.scrollTop;return V(i).direction==="rtl"&&(r+=Z(t.clientWidth,i.clientWidth)-o),{width:o,height:n,x:r,y:a}}var Tn=25;function Ln(t,e,i){i===void 0&&(i="viewport");let o=i==="layoutViewport",n=B(t),r=G(t),a=n.visualViewport,s=r.clientWidth,l=r.clientHeight,u=0,c=0;if(a){let g=!$e()||e==="fixed";o?g||(u=-a.offsetLeft,c=-a.offsetTop):(s=a.width,l=a.height,g&&(u=a.offsetLeft,c=a.offsetTop))}let m=r.getBoundingClientRect(),p=ze(r,m),f=n.document.compatMode==="BackCompat"?s-r.clientWidth:r.clientWidth-r.offsetWidth*Pe(r);if(p<=0&&f>0&&f/Pe(r.ownerDocument.body||r)<=Tn){let g=V(r).scrollbarGutter;g&&g!=="auto"&&(s-=f)}return{width:s,height:l,x:u,y:c}}function Dn(t,e){let i=ie(t,!0,e==="fixed"),o=i.top+t.clientTop,n=i.left+t.clientLeft,r=ee(t),a=t.clientWidth*r.x,s=t.clientHeight*r.y,l=n*r.x,u=o*r.y;return{width:a,height:s,x:l,y:u}}function wo(t,e,i){let o;if(e==="viewport"||e==="layoutViewport")o=Ln(t,i,e);else if(e==="document")o=On(G(t));else if(q(e))o=Dn(e,i);else{let n=So(t);o={x:e.x-n.x,y:e.y-n.y,width:e.width,height:e.height}}return $t(o)}function In(t,e){let i=e.get(t);if(i)return i;let o=J(t,[],!1).filter(s=>q(s)&&!_t(s)),n=null,r=V(t).position==="fixed",a=r?mt(t):t;for(;q(a)&&!_t(a);){let s=V(a),l=It(a),u=n?n.position:r?"fixed":"";if(!l&&(u==="fixed"||u==="absolute"&&s.position==="static")?o=o.filter(m=>m!==a):n=s,te(a)){let m=J(a,[],!1);o=o.filter(p=>!m.includes(p));break}a=mt(a)}return e.set(t,o),o}function Mn(t){let{element:e,boundary:i,rootBoundary:o,strategy:n}=t,a=[...i==="clippingAncestors"?te(e)?[]:In(e,this._c):[].concat(i),o],s=wo(e,a[0],n),l=s.top,u=s.right,c=s.bottom,m=s.left;for(let p=1;p<a.length;p++){let f=wo(e,a[p],n);l=Z(f.top,l),u=lt(f.right,u),c=lt(f.bottom,c),m=Z(f.left,m)}return{width:u-m,height:c-l,x:m,y:l}}function Nn(t){let{width:e,height:i}=xo(t);return{width:e,height:i}}function Bn(t,e,i,o){let n=dt(e),r=G(e),a=i==="fixed",s=ie(t,!0,a,e),l={scrollLeft:0,scrollTop:0},u=0,c=0;if((n||!a)&&((Dt(e)!=="body"||Jt(r))&&(l=ke(e)),n)){let f=ie(e,!0,a,e);u=f.x+e.clientLeft,c=f.y+e.clientTop}n||(u=ze(r));let m=!n&&!a?Eo(r,l):ct(0),p=q(e)?1:Pe(o);return{x:(s.left+l.scrollLeft-u-m.x)/p,y:(s.top+l.scrollTop-c-m.y)/p,width:s.width/p,height:s.height/p}}function ai(t){return V(t).position==="static"}function yo(t,e){if(!dt(t)||V(t).position==="fixed")return null;if(e)return e(t);let i=t.offsetParent;return G(t)===i&&(i=i.ownerDocument.body),i}function Ao(t,e){let i=B(t);if(te(t))return i;if(!dt(t)){let n=mt(t);for(;n&&!_t(n);){if(q(n)&&!ai(n))return n;n=mt(n)}return i}let o=yo(t,e);for(;o&&go(o)&&ai(o);)o=yo(o,e);return o&&_t(o)&&ai(o)&&!It(o)?i:o||bo(t)||i}var Un=async function(t){let e=this.getOffsetParent||Ao,i=this.getDimensions,o=await i(t.floating);return{reference:Bn(t.reference,await e(t.floating),t.strategy,t.floating),floating:{x:0,y:0,width:o.width,height:o.height}}};function Hn(t){return V(t).direction==="rtl"}var oe={convertOffsetParentRelativeRectToViewportRelativeRect:zn,getDocumentElement:G,getClippingRect:Mn,getOffsetParent:Ao,getElementRects:Un,getClientRects:Rn,getDimensions:Nn,getScale:ee,isElement:q,isRTL:Hn};function Co(t,e){return t.x===e.x&&t.y===e.y&&t.width===e.width&&t.height===e.height}function qn(t,e,i){let o=null,n,r=G(t);function a(){var c;clearTimeout(n),(c=o)==null||c.disconnect(),o=null}function s(c,m){c===void 0&&(c=!1),m===void 0&&(m=1),a();let p=t.getBoundingClientRect(),{left:f,top:g,width:b,height:w}=p;if(c||e(),!b||!w)return;let A=Gt(g),y=Gt(r.clientWidth-(f+b)),C=Gt(r.clientHeight-(g+w)),x=Gt(f),S={rootMargin:-A+"px "+-y+"px "+-C+"px "+-x+"px",threshold:Qt(0,m,1)||1},k=!0;function D(W){let R=W[0].intersectionRatio;if(!Co(p,t.getBoundingClientRect()))return s();if(R!==m){if(!k)return s();R?s(!1,R):n=setTimeout(()=>{s(!1,1e-7)},1e3)}k=!1}try{o=new IntersectionObserver(D,{...S,root:r.ownerDocument})}catch{o=new IntersectionObserver(D,S)}o.observe(t)}let l=B(t),u=()=>s(i);return l.addEventListener("resize",u),s(!0),()=>{l.removeEventListener("resize",u),a()}}function Re(t,e,i,o){o===void 0&&(o={});let{ancestorScroll:n=!0,ancestorResize:r=!0,elementResize:a=typeof ResizeObserver=="function",layoutShift:s=typeof IntersectionObserver=="function",animationFrame:l=!1}=o,u=si(t),c=n||r?[...u?J(u):[],...e?J(e):[]]:[];c.forEach($=>{n&&$.addEventListener("scroll",i),r&&$.addEventListener("resize",i)});let m=u&&s?qn(u,i,r):null,p=-1,f=null,g=-1,b=-1,w=!1;a&&(f=new ResizeObserver($=>{let S=!1,k=!1;$.forEach(D=>{let{target:W,contentRect:R}=D;if(W!==e){S=!0,k=!0;return}w&&(w=!1,S=!0);let{width:et,height:it}=R;(et!==g||it!==b)&&(S=!0),g=et,b=it}),S&&(f&&e&&(f.unobserve(e),cancelAnimationFrame(p),p=requestAnimationFrame(()=>{var D;(D=f)==null||D.observe(e)}),w=k),i())}),u&&!l&&f.observe(u),e&&f.observe(e));let A,y=null,C=!1;l&&x();function x(){let $=ie(t);y&&!Co(y,$)&&i(),y=$,C||(A=requestAnimationFrame(x))}return i(),()=>{var $;c.forEach(S=>{n&&S.removeEventListener("scroll",i),r&&S.removeEventListener("resize",i)}),m?.(),($=f)==null||$.disconnect(),f=null,l&&(C=!0,cancelAnimationFrame(A))}}var Oe=uo;var Te=mo,Le=co,li=ho;var $o=lo;var De=(t,e,i)=>{let o=new Map,n=i??{},r={...oe,...n.platform,_c:o};return so(t,e,{...n,platform:r})};var ci=new Set,M=class extends I{constructor(){super(...arguments),this.submenuCleanups=new Map,this.localize=new Q(this),this.userTypedQuery="",this.openSubmenuStack=[],this.originalTrigger=null,this.open=!1,this.size="m",this.placement="bottom-start",this.distance=0,this.skidding=0,this.handleDocumentKeyDown=t=>{let e=this.localize.dir()==="rtl";if(t.key==="Escape"&&this.open&&Xt(this)){let c=this.getTrigger();t.preventDefault(),t.stopPropagation(),this.originalTrigger=c,this.open=!1;return}let i=[...Bt()].find(c=>c.localName==="wa-dropdown-item"),o=i?.localName==="wa-dropdown-item",n=this.getCurrentSubmenuItem(),r=!!n,a=r?this.getSubmenuItems(n):this.getItems(),s=a.find(c=>c===i)??a.find(c=>c.active),l=s?a.indexOf(s):-1,u;if(t.key==="ArrowUp"&&(t.preventDefault(),t.stopPropagation(),l>0?u=a[l-1]:u=a[a.length-1]),t.key==="ArrowDown"&&(t.preventDefault(),t.stopPropagation(),l!==-1&&l<a.length-1?u=a[l+1]:u=a[0]),t.key===(e?"ArrowLeft":"ArrowRight")&&o&&s&&s.hasSubmenu){t.preventDefault(),t.stopPropagation(),s.submenuOpen=!0,this.addToSubmenuStack(s),setTimeout(()=>{let c=this.getSubmenuItems(s);c.length>0&&(c.forEach((m,p)=>m.active=p===0),c[0].focus({preventScroll:!0}))},0);return}if(t.key===(e?"ArrowRight":"ArrowLeft")&&r){t.preventDefault(),t.stopPropagation();let c=this.removeFromSubmenuStack();c&&(c.submenuOpen=!1,setTimeout(()=>{c.focus({preventScroll:!0}),c.active=!0,(c.slot==="submenu"?this.getSubmenuItems(c.parentElement):this.getItems()).forEach(p=>{p!==c&&(p.active=!1)})},0));return}if((t.key==="Home"||t.key==="End")&&(t.preventDefault(),t.stopPropagation(),u=t.key==="Home"?a[0]:a[a.length-1]),t.key==="Tab"&&(this.open=!1),t.key.length===1&&!(t.metaKey||t.ctrlKey||t.altKey)&&!(t.key===" "&&this.userTypedQuery==="")&&(clearTimeout(this.userTypedTimeout),this.userTypedTimeout=setTimeout(()=>{this.userTypedQuery=""},1e3),this.userTypedQuery+=t.key,a.some(c=>{let m=(c.textContent||"").trim().toLowerCase(),p=this.userTypedQuery.trim().toLowerCase();return m.startsWith(p)?(u=c,!0):!1})),u){t.preventDefault(),t.stopPropagation(),a.forEach(c=>c.active=c===u),u.focus({preventScroll:!0}),u.scrollIntoView({block:"nearest"});return}(t.key==="Enter"||t.key===" "&&this.userTypedQuery==="")&&o&&s&&(t.preventDefault(),t.stopPropagation(),s.hasSubmenu?(s.submenuOpen=!0,this.addToSubmenuStack(s),setTimeout(()=>{let c=this.getSubmenuItems(s);c.length>0&&(c.forEach((m,p)=>m.active=p===0),c[0].focus({preventScroll:!0}))},0)):this.makeSelection(s,t))},this.handleDocumentPointerDown=t=>{t.composedPath().some(o=>o instanceof HTMLElement?o===this||o.closest('wa-dropdown, [part="submenu"]'):!1)||(this.open=!1)},this.handleGlobalMouseMove=t=>{let e=this.getCurrentSubmenuItem();if(!e?.submenuOpen||!e.submenuElement)return;let i=e.submenuElement.getBoundingClientRect(),o=this.isSubmenuOnLeft(e),n=o?i.right:i.left,r=o?Math.max(t.clientX,n):Math.min(t.clientX,n),a=Math.max(i.top,Math.min(t.clientY,i.bottom));e.submenuElement.style.setProperty("--safe-triangle-cursor-x",`${r}px`),e.submenuElement.style.setProperty("--safe-triangle-cursor-y",`${a}px`);let s=t.composedPath(),l=()=>e.matches(":hover"),u=()=>!!e.submenuElement?.matches(":hover"),c=l()||!!s.find(p=>p===e),m=u()||!!s.find(p=>p instanceof HTMLElement&&p.closest('[part="submenu"]')===e.submenuElement);!c&&!m&&setTimeout(()=>{!l()&&!u()&&(e.submenuOpen=!1)},100)}}handleSizeChange(){Lt(this.localName,this.size)}connectedCallback(){super.connectedCallback(),this.hasUpdated&&this.open&&this.addOpenListeners()}disconnectedCallback(){super.disconnectedCallback(),clearInterval(this.userTypedTimeout),this.closeAllSubmenus(),this.submenuCleanups.forEach(t=>t()),this.submenuCleanups.clear(),document.removeEventListener("mousemove",this.handleGlobalMouseMove),document.removeEventListener("keydown",this.handleDocumentKeyDown),document.removeEventListener("pointerdown",this.handleDocumentPointerDown),Tt(this)}firstUpdated(t){super.firstUpdated(t),this.syncAriaAttributes()}async updated(t){if(t.has("open")){let e=t.get("open");if(e===this.open||e===void 0&&this.open===!1)return;this.customStates.set("open",this.open),this.open?await this.showMenu():await this.hideMenu()}t.has("size")&&this.syncItemSizes()}getItems(t=!1){let e=(this.defaultSlot?.assignedElements({flatten:!0})??[]).filter(i=>i.localName==="wa-dropdown-item");return t?e:e.filter(i=>!i.disabled)}getSubmenuItems(t,e=!1){let i=t.shadowRoot?.querySelector('slot[name="submenu"]')||t.querySelector('slot[name="submenu"]');if(!i)return[];let o=i.assignedElements({flatten:!0}).filter(n=>n.localName==="wa-dropdown-item");return e?o:o.filter(n=>!n.disabled)}syncItemSizes(){(this.defaultSlot?.assignedElements({flatten:!0})??[]).filter(e=>e.localName==="wa-dropdown-item").forEach(e=>e.size=this.size)}addToSubmenuStack(t){let e=this.openSubmenuStack.indexOf(t);e!==-1?this.openSubmenuStack=this.openSubmenuStack.slice(0,e+1):this.openSubmenuStack.push(t)}removeFromSubmenuStack(){return this.openSubmenuStack.pop()}getCurrentSubmenuItem(){let t=this.openSubmenuStack.findIndex(e=>!e.submenuOpen||!e.isConnected);return t!==-1&&this.openSubmenuStack.splice(t).forEach(e=>e.submenuOpen=!1),this.openSubmenuStack[this.openSubmenuStack.length-1]}closeAllSubmenus(){[...this.getItems(!0),...this.openSubmenuStack].forEach(e=>e.submenuOpen=!1),this.openSubmenuStack=[]}getTrigger(){return this.querySelector('[slot="trigger"]')}async showMenu(){if(!this.getTrigger()||!this.popup||!this.menu)return;let e=[...Bt()].pop(),i=new ge;if(this.dispatchEvent(i),i.defaultPrevented){this.open=!1;return}if(this.popup.active&&!this.menu.classList.contains("hide"))return;ci.forEach(u=>u.open=!1),this.popup.active=!0,this.open=!0,this.addOpenListeners(),this.syncAriaAttributes(),this.menu.classList.remove("hide");let o=Y(this.menu,"show");if(await this.popup.updateComplete,await new Promise(u=>requestAnimationFrame(()=>u())),!this.open||!this.isConnected)return;let n=this.getCurrentSubmenuItem(),r=n?this.getSubmenuItems(n):this.getItems(),a=this.defaultSlot.assignedElements({flatten:!0}),s=[...Bt()],l=s.find(u=>u instanceof HTMLElement&&u.closest("wa-dropdown")===this&&!u.matches(":disabled, [disabled]")&&a.some(c=>c.contains(u)));if(l||s.pop()===e){let u=l??r[0];r.forEach(c=>c.active=c===u),l||r[0]?.focus({preventScroll:!0})}await o,!(!this.open||!this.isConnected)&&this.dispatchEvent(new we)}async hideMenu(){if(!this.popup||!this.menu)return;let t=new be({source:this});if(this.dispatchEvent(t),t.defaultPrevented){this.open=!0,this.originalTrigger=null;return}this.closeAllSubmenus();let e=this.originalTrigger;this.originalTrigger=null,this.open=!1,ci.delete(this),Tt(this),this.syncAriaAttributes(),document.removeEventListener("keydown",this.handleDocumentKeyDown),document.removeEventListener("pointerdown",this.handleDocumentPointerDown),document.removeEventListener("mousemove",this.handleGlobalMouseMove),this.menu.classList.remove("show"),await Y(this.menu,"hide"),!this.open&&(this.popup.active=this.open,this.dispatchEvent(new ve),e?.focus({preventScroll:!0}))}addOpenListeners(){ci.add(this),ye(this),document.addEventListener("keydown",this.handleDocumentKeyDown),document.addEventListener("pointerdown",this.handleDocumentPointerDown),document.addEventListener("mousemove",this.handleGlobalMouseMove)}handleMenuClick(t){let e=t.target.closest("wa-dropdown-item");if(!(!e||e.disabled)){if(e.hasSubmenu){e.submenuOpen||(e.submenuOpen=!0),t.stopPropagation();return}this.makeSelection(e,t)}}async handleMenuSlotChange(){let t=this.getItems(!0);await Promise.all(t.map(o=>o.updateComplete)),this.syncItemSizes();let e=t.some(o=>o.type==="checkbox"),i=t.some(o=>o.hasSubmenu);t.forEach((o,n)=>{o.setAttribute("aria-posinset",String(n+1)),o.setAttribute("aria-setsize",String(t.length)),o.active=n===0,o.checkboxAdjacent=e,o.submenuAdjacent=i})}handleTriggerClick(){this.open=!this.open}handleSubmenuOpening(t){let e=t.detail.item,i=t.composedPath(),o=i.slice(0,i.indexOf(this)).filter(n=>n instanceof Element&&n.localName==="wa-dropdown-item").reverse();o.every((n,r)=>this.openSubmenuStack[r]===n)||(this.openSubmenuStack.filter(n=>!o.includes(n)).forEach(n=>n.submenuOpen=!1),this.openSubmenuStack=o),this.setupSubmenuPosition(e),this.processSubmenuItems(e)}setupSubmenuPosition(t){if(!t.submenuElement)return;this.cleanupSubmenuPosition(t);let e=Re(t,t.submenuElement,()=>this.positionSubmenu(t));this.submenuCleanups.set(t,e);let i=t.submenuElement.querySelector('slot[name="submenu"]');i&&(i.removeEventListener("slotchange",M.handleSubmenuSlotChange),i.addEventListener("slotchange",M.handleSubmenuSlotChange),M.handleSubmenuSlotChange({target:i}))}static handleSubmenuSlotChange(t){let e=t.target;if(!e)return;let i=e.assignedElements().filter(r=>r.localName==="wa-dropdown-item");if(i.length===0)return;let o=i.some(r=>r.hasSubmenu),n=i.some(r=>r.type==="checkbox");i.forEach(r=>{r.submenuAdjacent=o,r.checkboxAdjacent=n})}processSubmenuItems(t){if(!t.submenuElement)return;let e=this.getSubmenuItems(t,!0),i=e.some(o=>o.hasSubmenu);e.forEach(o=>{o.submenuAdjacent=i})}cleanupSubmenuPosition(t){let e=this.submenuCleanups.get(t);e&&(e(),this.submenuCleanups.delete(t))}positionSubmenu(t){if(!t.submenuElement)return;let i=this.localize.dir()==="rtl"?"left-start":"right-start";De(t,t.submenuElement,{placement:i,middleware:[Oe({mainAxis:0,crossAxis:-5}),Le({fallbackStrategy:"bestFit"}),Te({padding:8,crossAxis:!0})]}).then(({x:o,y:n,placement:r})=>{t.submenuElement.setAttribute("data-placement",r),Object.assign(t.submenuElement.style,{left:`${o}px`,top:`${n}px`}),this.updateSafeTriangleCoordinates(t)})}isSubmenuOnLeft(t){return t.submenuElement.getAttribute("data-placement")?.startsWith("left")??!1}updateSafeTriangleCoordinates(t){if(!t.submenuElement||!t.submenuOpen)return;if(document.activeElement?.matches(":focus-visible")){t.submenuElement.style.setProperty("--safe-triangle-visible","none");return}t.submenuElement.style.setProperty("--safe-triangle-visible","block");let i=t.submenuElement.getBoundingClientRect(),o=this.isSubmenuOnLeft(t)?i.right:i.left;t.submenuElement.style.setProperty("--safe-triangle-submenu-start-x",`${o}px`),t.submenuElement.style.setProperty("--safe-triangle-submenu-start-y",`${i.top}px`),t.submenuElement.style.setProperty("--safe-triangle-submenu-end-x",`${o}px`),t.submenuElement.style.setProperty("--safe-triangle-submenu-end-y",`${i.bottom}px`)}makeSelection(t,e){let i=this.getTrigger();if(t.disabled)return;t.type==="checkbox"&&(t.checked=!t.checked);let o=new xi({item:t});this.dispatchEvent(o),o.defaultPrevented||(t.navigate(e),this.open=!1,i?.focus({preventScroll:!0}))}async syncAriaAttributes(){let t=this.getTrigger(),e;t&&(t.localName==="wa-button"?(await customElements.whenDefined("wa-button"),await t.updateComplete,e=t.shadowRoot.querySelector('[part~="button"]')):e=t,e.hasAttribute("id")||e.setAttribute("id",Fi("wa-dropdown-trigger-")),e.setAttribute("aria-haspopup","menu"),e.setAttribute("aria-expanded",this.open?"true":"false"),this.menu?.setAttribute("aria-expanded","false"))}render(){let t=this.didSSR&&!this.hasUpdated?this.open:this.popup?.active;return _`
      <wa-popup
        placement=${this.placement}
        distance=${this.distance}
        skidding=${this.skidding}
        ?active=${t}
        flip
        flip-fallback-strategy="best-fit"
        shift
        shift-padding="10"
        auto-size="both"
        auto-size-padding="10"
      >
        <slot
          name="trigger"
          slot="anchor"
          @click=${this.handleTriggerClick}
          @slotchange=${this.syncAriaAttributes}
        ></slot>
        <div
          id="menu"
          part="menu"
          role="menu"
          tabindex="-1"
          aria-orientation="vertical"
          @click=${this.handleMenuClick}
          @submenu-opening=${this.handleSubmenuOpening}
        >
          <slot @slotchange=${this.handleMenuSlotChange}></slot>
        </div>
      </wa-popup>
    `}};M.css=[xe,qi];d([N("slot:not([name])")],M.prototype,"defaultSlot",2);d([N("#menu")],M.prototype,"menu",2);d([N("wa-popup")],M.prototype,"popup",2);d([h({type:Boolean,reflect:!0})],M.prototype,"open",2);d([h({reflect:!0})],M.prototype,"size",2);d([U("size")],M.prototype,"handleSizeChange",1);d([h({reflect:!0})],M.prototype,"placement",2);d([h({type:Number})],M.prototype,"distance",2);d([h({type:Number})],M.prototype,"skidding",2);M=d([H("wa-dropdown")],M);var ko=z`
  :host {
    display: flex;
    position: relative;
    align-items: center;
    padding: 0.5em 1em;
    border-radius: var(--wa-border-radius-s);
    isolation: isolate;
    color: var(--wa-color-text-normal);
    line-height: var(--wa-line-height-condensed);
    cursor: pointer;
    transition:
      var(--wa-transition-fast) background-color var(--wa-transition-easing),
      var(--wa-transition-fast) color var(--wa-transition-easing);
  }

  @media (hover: hover) {
    :host(:hover:not(:state(disabled))) {
      background-color: var(--wa-color-neutral-fill-normal);
    }
  }

  :host(:state(submenu-open)) {
    background-color: var(--wa-color-neutral-fill-normal);
  }

  :host(:focus-visible) {
    z-index: 1;
    outline: var(--wa-focus-ring);
    background-color: var(--wa-color-neutral-fill-normal);
  }

  :host(:state(disabled)),
  :host([disabled]) {
    opacity: 0.5;
    cursor: not-allowed;
  }

  /* Danger variant */
  :host([variant='danger']),
  :host([variant='danger']) #details {
    color: var(--wa-color-danger-on-quiet);
  }

  @media (hover: hover) {
    :host([variant='danger']:hover) {
      background-color: var(--wa-color-danger-fill-normal);
      color: var(--wa-color-danger-on-normal);
    }
  }

  :host([variant='danger']:state(submenu-open)),
  :host([variant='danger']:focus-visible) {
    background-color: var(--wa-color-danger-fill-normal);
    color: var(--wa-color-danger-on-normal);
  }

  :host([checkbox-adjacent]) {
    padding-inline-start: 2em;
  }

  /* Only add padding when item actually has a submenu */
  :host([submenu-adjacent]:not(:state(has-submenu))) #details {
    padding-inline-end: 0;
  }

  :host(:state(has-submenu)[submenu-adjacent]) #details {
    padding-inline-end: 1.75em;
  }

  /* The link only exists to be clicked programmatically. */
  #link {
    display: none;
  }

  /* The start margin cancels the check's width (1.25em) and end margin, so checked and unchecked items line up */
  #check {
    visibility: hidden;
    margin-inline-start: -1.75em;
    margin-inline-end: 0.5em;
    font-size: var(--wa-font-size-smaller);
  }

  :host(:state(checked)) #check {
    visibility: visible;
  }

  #icon ::slotted(*) {
    display: flex;
    flex: 0 0 auto;
    align-items: center;
    margin-inline-end: 0.75em !important;
    font-size: var(--wa-font-size-smaller);
  }

  #label {
    flex: 1 1 auto;
    min-width: 0;
  }

  #details {
    display: flex;
    flex: 0 0 auto;
    align-items: center;
    justify-content: end;
    color: var(--wa-color-text-quiet);
    font-size: var(--wa-font-size-smaller) !important;
  }

  #details ::slotted(*) {
    margin-inline-start: 2em !important;
  }

  /* Submenu indicator icon */
  #submenu-indicator {
    position: absolute;
    inset-inline-end: 1em;
    color: var(--wa-color-neutral-on-quiet);
    font-size: var(--wa-font-size-smaller);
  }

  /* Flip chevron icon when RTL */
  :host(:dir(rtl)) #submenu-indicator {
    transform: scaleX(-1);
  }

  /* Submenu styles */
  #submenu {
    display: flex;
    z-index: 10;
    position: absolute;
    top: 0;
    left: 0;
    flex-direction: column;
    width: max-content;
    margin: 0;
    padding: 0.25em;
    border: var(--wa-border-style) var(--wa-border-width-s) var(--wa-color-surface-border);
    border-radius: var(--wa-border-radius-m);
    background-color: var(--wa-color-surface-raised);
    box-shadow: var(--wa-shadow-m);
    color: var(--wa-color-text-normal);
    text-align: start;
    user-select: none;

    /* Override default popover styles */
    &[popover] {
      margin: 0;
      inset: auto;
      padding: 0.25em;
      overflow: visible;
      border-radius: var(--wa-border-radius-m);
    }

    &.show {
      animation: submenu-show var(--show-duration, var(--wa-transition-fast)) ease;
    }

    &.hide {
      animation: submenu-show var(--hide-duration, var(--wa-transition-fast)) ease reverse;
    }

    /* Submenu placement transform origins */
    &[data-placement^='top'] {
      transform-origin: bottom;
    }

    &[data-placement^='bottom'] {
      transform-origin: top;
    }

    &[data-placement^='left'] {
      transform-origin: right;
    }

    &[data-placement^='right'] {
      transform-origin: left;
    }

    &[data-placement='left-start'] {
      transform-origin: right top;
    }

    &[data-placement='left-end'] {
      transform-origin: right bottom;
    }

    &[data-placement='right-start'] {
      transform-origin: left top;
    }

    &[data-placement='right-end'] {
      transform-origin: left bottom;
    }

    /* Safe triangle styling */
    &::before {
      display: none;
      z-index: 9;
      position: fixed;
      top: 0;
      right: 0;
      bottom: 0;
      left: 0;
      background-color: transparent;
      content: '';
      clip-path: polygon(
        var(--safe-triangle-cursor-x, 0) var(--safe-triangle-cursor-y, 0),
        var(--safe-triangle-submenu-start-x, 0) var(--safe-triangle-submenu-start-y, 0),
        var(--safe-triangle-submenu-end-x, 0) var(--safe-triangle-submenu-end-y, 0)
      );
      pointer-events: auto; /* Enable mouse events on the triangle */
    }

    &[data-visible]::before {
      display: block;
    }
  }

  ::slotted(wa-dropdown-item) {
    font-size: inherit;
  }

  ::slotted(wa-divider) {
    --spacing: 0.25em;
  }

  @keyframes submenu-show {
    from {
      scale: 0.9;
      opacity: 0;
    }
    to {
      scale: 1;
      opacity: 1;
    }
  }
`;var Mt=class{constructor(t,...e){this.slotNames=[],this.handleSlotChange=i=>{let o=i.target;(this.slotNames.includes("[default]")&&!o.name||o.name&&this.slotNames.includes(o.name))&&this.host.requestUpdate()},(this.host=t).addController(this),this.slotNames=e}hasDefaultSlot(){return this.host.childNodes?[...this.host.childNodes].some(t=>{if(t.nodeType===Node.TEXT_NODE&&t.textContent.trim()!=="")return!0;if(t.nodeType===Node.ELEMENT_NODE){let e=t;if(e.tagName.toLowerCase()==="wa-visually-hidden")return!1;if(!e.hasAttribute("slot"))return!0}return!1}):!1}hasNamedSlot(t){return this.host.querySelector?.(`:scope > [slot="${t}"]`)!==null}test(t,e){return e&&this.host.didSSR&&!this.host.hasUpdated?!!this.host[e]:t==="[default]"?this.hasDefaultSlot():this.hasNamedSlot(t)}hostConnected(){let t=this.host.shadowRoot;t&&"addEventListener"in t&&t.addEventListener("slotchange",this.handleSlotChange)}hostDisconnected(){let t=this.host.shadowRoot;t&&"removeEventListener"in t&&t.removeEventListener("slotchange",this.handleSlotChange)}};var T=t=>t??O;var P=class extends I{constructor(){super(...arguments),this.hasSlotController=new Mt(this,"[default]","start","end"),this.active=!1,this.variant="default",this.size="m",this.checkboxAdjacent=!1,this.submenuAdjacent=!1,this.type="normal",this.checked=!1,this.disabled=!1,this.submenuOpen=!1,this.hasSubmenu=!1,this.handleSlotChange=()=>{this.hasSubmenu=this.hasSlotController.test("submenu"),this.updateHasSubmenuState(),this.hasSubmenu?(this.setAttribute("aria-haspopup","menu"),this.setAttribute("aria-expanded",this.submenuOpen?"true":"false")):(this.removeAttribute("aria-haspopup"),this.removeAttribute("aria-expanded"))},this.handleHostClick=t=>{this.disabled&&(t.preventDefault(),t.stopImmediatePropagation())},this.handleClick=t=>{this.disabled&&(t.preventDefault(),t.stopImmediatePropagation())},this.handlePointerEnter=t=>{t.pointerType==="mouse"&&this.hasSubmenu&&!this.disabled&&(this.notifyParentOfOpening(),this.submenuOpen=!0)}}handleSizeChange(){Lt(this.localName,this.size)}connectedCallback(){super.connectedCallback(),this.addEventListener?.("click",this.handleHostClick),this.addEventListener?.("pointerenter",this.handlePointerEnter),this.shadowRoot?.addEventListener?.("click",this.handleClick,{capture:!0}),this.shadowRoot?.addEventListener?.("slotchange",this.handleSlotChange)}disconnectedCallback(){super.disconnectedCallback(),this.closeSubmenu(),this.removeEventListener?.("click",this.handleHostClick),this.removeEventListener?.("pointerenter",this.handlePointerEnter),this.shadowRoot?.removeEventListener?.("click",this.handleClick,{capture:!0}),this.shadowRoot?.removeEventListener?.("slotchange",this.handleSlotChange)}firstUpdated(t){super.firstUpdated(t),this.setAttribute("tabindex","-1"),this.hasSubmenu=this.hasSlotController.test("submenu"),this.updateHasSubmenuState()}updated(t){t.has("active")&&(this.setAttribute("tabindex",this.active?"0":"-1"),this.customStates.set("active",this.active)),t.has("checked")&&(this.type==="checkbox"?this.setAttribute("aria-checked",this.checked?"true":"false"):this.removeAttribute("aria-checked"),this.customStates.set("checked",this.checked)),t.has("disabled")&&(this.setAttribute("aria-disabled",this.disabled?"true":"false"),this.customStates.set("disabled",this.disabled)),t.has("type")&&(this.type==="checkbox"?(this.setAttribute("role","menuitemcheckbox"),this.setAttribute("aria-checked",this.checked?"true":"false")):(this.setAttribute("role","menuitem"),this.removeAttribute("aria-checked"))),(t.has("href")||t.has("hasSubmenu"))&&this.customStates.set("link",this.isLink()),t.has("submenuOpen")&&(this.customStates.set("submenu-open",this.submenuOpen),this.submenuOpen?this.openSubmenu():this.closeSubmenu())}updateHasSubmenuState(){this.customStates.set("has-submenu",this.hasSubmenu)}async openSubmenu(){let t=this.submenuElement;!this.hasSubmenu||!t||!this.isConnected||(this.notifyParentOfOpening(),t.classList.remove("hide"),t.showPopover?.(),t.hidden=!1,t.setAttribute("data-visible",""),this.submenuOpen=!0,this.setAttribute("aria-expanded","true"),await Y(t,"show"),this.submenuOpen&&setTimeout(()=>{if(this.closest("wa-dropdown-item:not([submenuopen])")||this.hasFocusInSubmenu())return;let e=this.getSubmenuItems();e.length>0&&(e.forEach((i,o)=>i.active=o===0),e[0].focus({preventScroll:!0}))},0))}notifyParentOfOpening(){let t=new CustomEvent("submenu-opening",{bubbles:!0,composed:!0,detail:{item:this}});this.dispatchEvent(t);let e=this.parentElement;e&&[...e.children].filter(o=>o!==this&&o.localName==="wa-dropdown-item"&&o.getAttribute("slot")===this.getAttribute("slot")&&o.submenuOpen).forEach(o=>{o.submenuOpen=!1})}async closeSubmenu(){let t=this.submenuElement;!this.hasSubmenu||!t||(this.submenuOpen=!1,this.setAttribute("aria-expanded","false"),this.hasFocusInSubmenu()&&this.focus({preventScroll:!0}),t.hidden||(await Y(t,"hide"),this.submenuOpen||(t.hidden=!0,t.removeAttribute("data-visible"),t.isConnected&&t.hidePopover?.())))}hasFocusInSubmenu(){return this.getSubmenuItems().some(t=>t.contains(t.getRootNode().activeElement))}isLink(){return!!this.href&&!this.hasSubmenu}navigate(t){let e=this.linkElement;if(!this.isLink()||this.disabled||!e)return;let i=!1,o=()=>{i||(i=!0,t?.type&&window.removeEventListener(t.type,n),!(t instanceof MouseEvent&&t.defaultPrevented)&&e.dispatchEvent(new MouseEvent("click",{bubbles:!1,cancelable:!0,composed:!1,altKey:t?.altKey??!1,ctrlKey:t?.ctrlKey??!1,metaKey:t?.metaKey??!1,shiftKey:t?.shiftKey??!1})))},n=r=>{r===t&&o()};if(!t||!t.bubbles||t.eventPhase===Event.NONE){o();return}window.addEventListener(t.type,n),setTimeout(o)}getSubmenuItems(){return(this.submenuElement?.querySelector('slot[name="submenu"]')?.assignedElements({flatten:!0})??[]).filter(e=>e.localName==="wa-dropdown-item"&&!e.disabled)}render(){return _`
      ${this.href?_`
            <a
              id="link"
              href=${this.href}
              target=${T(this.target)}
              rel=${T(this.rel)}
              download=${T(this.download)}
              tabindex="-1"
              aria-hidden="true"
            ></a>
          `:""}
      ${this.type==="checkbox"?_`
            <wa-icon
              id="check"
              part="checkmark"
              exportparts="svg:checkmark__svg"
              library="system"
              name="check"
            ></wa-icon>
          `:""}

      <span id="icon" part="icon">
        <slot name="icon"></slot>
      </span>

      <span id="label" part="label">
        <slot></slot>
      </span>

      <span id="details" part="details">
        <slot name="details"></slot>
      </span>

      ${this.hasSubmenu?_`
            <wa-icon
              id="submenu-indicator"
              part="submenu-icon"
              exportparts="svg:submenu-icon__svg"
              library="system"
              name="chevron-right"
            ></wa-icon>
          `:""}
      ${this.hasSubmenu?_`
            <div
              id="submenu"
              part="submenu"
              popover="manual"
              role="menu"
              tabindex="-1"
              aria-orientation="vertical"
              hidden
            >
              <slot name="submenu"></slot>
            </div>
          `:_`<slot name="submenu" hidden></slot>`}
    `}};P.css=ko;d([N("#submenu")],P.prototype,"submenuElement",2);d([N("#link")],P.prototype,"linkElement",2);d([h({type:Boolean})],P.prototype,"active",2);d([h({reflect:!0})],P.prototype,"variant",2);d([h({reflect:!0})],P.prototype,"size",2);d([U("size")],P.prototype,"handleSizeChange",1);d([h({attribute:"checkbox-adjacent",type:Boolean,reflect:!0})],P.prototype,"checkboxAdjacent",2);d([h({attribute:"submenu-adjacent",type:Boolean,reflect:!0})],P.prototype,"submenuAdjacent",2);d([h()],P.prototype,"value",2);d([h({reflect:!0})],P.prototype,"type",2);d([h({type:Boolean})],P.prototype,"checked",2);d([h({type:Boolean,reflect:!0})],P.prototype,"disabled",2);d([h({type:Boolean,reflect:!0})],P.prototype,"submenuOpen",2);d([h({reflect:!0})],P.prototype,"href",2);d([h()],P.prototype,"target",2);d([h()],P.prototype,"rel",2);d([h()],P.prototype,"download",2);d([xt()],P.prototype,"hasSubmenu",2);P=d([H("wa-dropdown-item")],P);var _o=class extends Event{constructor(){super("wa-reposition",{bubbles:!0,cancelable:!1,composed:!0})}};var Po=z`
  :host {
    --arrow-color: black;
    --arrow-size: var(--wa-tooltip-arrow-size);
    --popup-border-width: 0px;
    --show-duration: var(--wa-transition-fast);
    --hide-duration: var(--wa-transition-fast);

    /*
     * These properties are computed to account for the arrow's dimensions after being rotated 45º. The constant
     * 0.7071 is derived from sin(45) to calculate the length of the arrow after rotation.
     *
     * The diamond will be translated inward by --arrow-base-offset, the border thickness, to centralise it on
     * the inner edge of the popup border. This also means we need to increase the size of the arrow by the
     * same amount to compensate.
     *
     * A diamond shaped clipping mask is used to avoid overlap of popup content. This extends slightly inward so
     * the popup border is covered with no sub-pixel rounding artifacts. The diamond corners are mitred at 22.5º
     * to properly merge any arrow border with the popup border. The constant 1.4142 is derived from 1 + tan(22.5).
     *
     */
    --arrow-base-offset: var(--popup-border-width);
    --arrow-size-diagonal: calc((var(--arrow-size) + var(--arrow-base-offset)) * 0.7071);
    --arrow-padding-offset: calc(var(--arrow-size-diagonal) - var(--arrow-size));
    --arrow-size-div: calc(var(--arrow-size-diagonal) * 2);
    --arrow-clipping-corner: calc(var(--arrow-base-offset) * 1.4142);

    display: contents;
  }

  .popup {
    position: absolute;
    isolation: isolate;
    max-width: var(--auto-size-available-width, none);
    max-height: var(--auto-size-available-height, none);

    /* Clear UA styles for [popover] */
    :where(&) {
      inset: unset;
      padding: unset;
      margin: unset;
      width: unset;
      height: unset;
      color: unset;
      background: unset;
      border: unset;
      overflow: unset;
    }
  }

  .popup-fixed {
    position: fixed;
  }

  .popup:not(.popup-active) {
    display: none;
  }

  .arrow {
    position: absolute;
    width: var(--arrow-size-div);
    height: var(--arrow-size-div);
    background: var(--arrow-color);
    z-index: 3;
    clip-path: polygon(
      var(--arrow-clipping-corner) 100%,
      var(--arrow-base-offset) calc(100% - var(--arrow-base-offset)),
      calc(var(--arrow-base-offset) - 2px) calc(100% - var(--arrow-base-offset)),
      calc(100% - var(--arrow-base-offset)) calc(var(--arrow-base-offset) - 2px),
      calc(100% - var(--arrow-base-offset)) var(--arrow-base-offset),
      100% var(--arrow-clipping-corner),
      100% 100%
    );
    rotate: 45deg;
  }

  :host([data-current-placement|='left']) .arrow {
    rotate: -45deg;
  }

  :host([data-current-placement|='right']) .arrow {
    rotate: 135deg;
  }

  :host([data-current-placement|='bottom']) .arrow {
    rotate: 225deg;
  }

  /* Hover bridge */
  .popup-hover-bridge:not(.popup-hover-bridge-visible) {
    display: none;
  }

  .popup-hover-bridge {
    position: fixed;
    z-index: 899;
    top: 0;
    right: 0;
    bottom: 0;
    left: 0;
    clip-path: polygon(
      var(--hover-bridge-top-left-x, 0) var(--hover-bridge-top-left-y, 0),
      var(--hover-bridge-top-right-x, 0) var(--hover-bridge-top-right-y, 0),
      var(--hover-bridge-bottom-right-x, 0) var(--hover-bridge-bottom-right-y, 0),
      var(--hover-bridge-bottom-left-x, 0) var(--hover-bridge-bottom-left-y, 0)
    );
  }

  /* Built-in animations */
  .show {
    animation: show var(--show-duration) ease;
  }

  .hide {
    animation: show var(--hide-duration) ease reverse;
  }

  @keyframes show {
    from {
      opacity: 0;
    }
    to {
      opacity: 1;
    }
  }

  .show-with-scale {
    animation: show-with-scale var(--show-duration) ease;
  }

  .hide-with-scale {
    animation: show-with-scale var(--hide-duration) ease reverse;
  }

  @keyframes show-with-scale {
    from {
      opacity: 0;
      scale: 0.8;
    }
    to {
      opacity: 1;
      scale: 1;
    }
  }
`;function zo(t){return Wn(t)}function di(t){return t.assignedSlot?t.assignedSlot:t.parentNode instanceof ShadowRoot?t.parentNode.host:t.parentNode}function Wn(t){for(let e=t;e;e=di(e))if(e instanceof Element&&getComputedStyle(e).display==="none")return null;for(let e=di(t);e;e=di(e)){if(!(e instanceof Element))continue;let i=getComputedStyle(e);if(i.display!=="contents"&&(i.position!=="static"||It(i)||e.tagName==="BODY"))return e}return null}var Ro={ATTRIBUTE:1,CHILD:2,PROPERTY:3,BOOLEAN_ATTRIBUTE:4,EVENT:5,ELEMENT:6},Oo=t=>(...e)=>({_$litDirective$:t,values:e}),Ie=class{constructor(e){}get _$AU(){return this._$AM._$AU}_$AT(e,i,o){this._$Ct=e,this._$AM=i,this._$Ci=o}_$AS(e,i){return this.update(e,i)}update(e,i){return this.render(...i)}};var Pt=Oo(class extends Ie{constructor(t){if(super(t),t.type!==Ro.ATTRIBUTE||t.name!=="class"||t.strings?.length>2)throw Error("`classMap()` can only be used in the `class` attribute and must be the only part in the attribute.")}render(t){return" "+Object.keys(t).filter(e=>t[e]).join(" ")+" "}update(t,[e]){if(this.st===void 0){this.st=new Set,t.strings!==void 0&&(this.nt=new Set(t.strings.join(" ").split(/\s/).filter(o=>o!=="")));for(let o in e)e[o]&&!this.nt?.has(o)&&this.st.add(o);return this.render(e)}let i=t.element.classList;for(let o of this.st)o in e||(i.remove(o),this.st.delete(o));for(let o in e){let n=!!e[o];n===this.st.has(o)||this.nt?.has(o)||(n?(i.add(o),this.st.add(o)):(i.remove(o),this.st.delete(o)))}return at}});function To(t){return t!==null&&typeof t=="object"&&"getBoundingClientRect"in t&&("contextElement"in t?t instanceof Element:!0)}var Vn=!!globalThis?.HTMLElement?.prototype.hasOwnProperty("popover"),E=class extends I{constructor(){super(...arguments),this.localize=new Q(this),this.SUPPORTS_POPOVER=!1,this.active=!1,this.placement="top",this.boundary="viewport",this.distance=0,this.skidding=0,this.arrow=!1,this.arrowPlacement="anchor",this.arrowPadding=10,this.flip=!1,this.flipFallbackPlacements="",this.flipFallbackStrategy="best-fit",this.flipPadding=0,this.shift=!1,this.shiftPadding=0,this.autoSizePadding=0,this.hoverBridge=!1,this.updateHoverBridge=()=>{if(this.hoverBridge&&this.anchorEl&&this.popup){let t=this.anchorEl.getBoundingClientRect(),e=this.popup.getBoundingClientRect(),i=this.placement.includes("top")||this.placement.includes("bottom"),o=0,n=0,r=0,a=0,s=0,l=0,u=0,c=0;i?t.top<e.top?(o=t.left,n=t.bottom,r=t.right,a=t.bottom,s=e.left,l=e.top,u=e.right,c=e.top):(o=e.left,n=e.bottom,r=e.right,a=e.bottom,s=t.left,l=t.top,u=t.right,c=t.top):t.left<e.left?(o=t.right,n=t.top,r=e.left,a=e.top,s=t.right,l=t.bottom,u=e.left,c=e.bottom):(o=e.right,n=e.top,r=t.left,a=t.top,s=e.right,l=e.bottom,u=t.left,c=t.bottom),this.style.setProperty("--hover-bridge-top-left-x",`${o}px`),this.style.setProperty("--hover-bridge-top-left-y",`${n}px`),this.style.setProperty("--hover-bridge-top-right-x",`${r}px`),this.style.setProperty("--hover-bridge-top-right-y",`${a}px`),this.style.setProperty("--hover-bridge-bottom-left-x",`${s}px`),this.style.setProperty("--hover-bridge-bottom-left-y",`${l}px`),this.style.setProperty("--hover-bridge-bottom-right-x",`${u}px`),this.style.setProperty("--hover-bridge-bottom-right-y",`${c}px`)}}}async connectedCallback(){super.connectedCallback(),await this.updateComplete,this.SUPPORTS_POPOVER=Vn,this.start()}disconnectedCallback(){super.disconnectedCallback(),this.stop()}async updated(t){super.updated(t),t.has("active")&&(this.active?this.start():this.stop()),t.has("anchor")&&this.handleAnchorChange(),this.active&&(await this.updateComplete,this.reposition())}async handleAnchorChange(){if(await this.stop(),this.anchor&&typeof this.anchor=="string"){let t=this.getRootNode();this.anchorEl=t.getElementById(this.anchor)}else this.anchor instanceof Element||To(this.anchor)?this.anchorEl=this.anchor:this.anchorEl=this.querySelector('[slot="anchor"]');this.anchorEl instanceof HTMLSlotElement&&(this.anchorEl=this.anchorEl.assignedElements({flatten:!0})[0]),this.anchorEl&&this.start()}start(){if(!this.anchorEl||!this.active||!this.isConnected)return;this.cleanup?.(),this.cleanup=void 0,this.popup?.showPopover?.();let t=Re(this.anchorEl,this.popup,()=>{this.reposition()});if(!this.active||!this.isConnected){t();return}this.cleanup=t}async stop(){return new Promise(t=>{this.popup?.hidePopover?.(),this.cleanup?(this.cleanup(),this.cleanup=void 0,this.removeAttribute("data-current-placement"),this.style.removeProperty("--auto-size-available-width"),this.style.removeProperty("--auto-size-available-height"),requestAnimationFrame(()=>t())):t()})}reposition(){if(!this.active||!this.anchorEl||!this.popup)return;let t=[Oe({mainAxis:this.distance,crossAxis:this.skidding})];this.sync?t.push(li({apply:({rects:o})=>{let n=this.sync==="width"||this.sync==="both",r=this.sync==="height"||this.sync==="both";this.popup.style.width=n?`${o.reference.width}px`:"",this.popup.style.height=r?`${o.reference.height}px`:""}})):(this.popup.style.width="",this.popup.style.height="");let e;this.SUPPORTS_POPOVER&&!To(this.anchor)&&this.boundary==="scroll"&&(e=J(this.anchorEl).filter(o=>o instanceof Element)),this.flip&&t.push(Le({boundary:this.flipBoundary||e,fallbackPlacements:this.flipFallbackPlacements,fallbackStrategy:this.flipFallbackStrategy==="best-fit"?"bestFit":"initialPlacement",padding:this.flipPadding})),this.shift&&t.push(Te({boundary:this.shiftBoundary||e,padding:this.shiftPadding})),this.autoSize?t.push(li({boundary:this.autoSizeBoundary||e,padding:this.autoSizePadding,apply:({availableWidth:o,availableHeight:n})=>{this.autoSize==="vertical"||this.autoSize==="both"?this.style.setProperty("--auto-size-available-height",`${n}px`):this.style.removeProperty("--auto-size-available-height"),this.autoSize==="horizontal"||this.autoSize==="both"?this.style.setProperty("--auto-size-available-width",`${o}px`):this.style.removeProperty("--auto-size-available-width")}})):(this.style.removeProperty("--auto-size-available-width"),this.style.removeProperty("--auto-size-available-height")),this.arrow&&t.push($o({element:this.arrowEl,padding:this.arrowPadding}));let i=this.SUPPORTS_POPOVER?o=>oe.getOffsetParent(o,zo):oe.getOffsetParent;De(this.anchorEl,this.popup,{placement:this.placement,middleware:t,strategy:this.SUPPORTS_POPOVER?"absolute":"fixed",platform:{...oe,getOffsetParent:i}}).then(({x:o,y:n,middlewareData:r,placement:a})=>{let s=this.localize.dir()==="rtl",l={top:"bottom",right:"left",bottom:"top",left:"right"}[a.split("-")[0]];if(this.setAttribute("data-current-placement",a),Object.assign(this.popup.style,{left:`${o}px`,top:`${n}px`}),this.arrow){let u=r.arrow.x,c=r.arrow.y,m="",p="",f="",g="";if(this.arrowPlacement==="start"){let b=typeof u=="number"?`calc(${this.arrowPadding}px - var(--arrow-padding-offset))`:"";m=typeof c=="number"?`calc(${this.arrowPadding}px - var(--arrow-padding-offset))`:"",p=s?b:"",g=s?"":b}else if(this.arrowPlacement==="end"){let b=typeof u=="number"?`calc(${this.arrowPadding}px - var(--arrow-padding-offset))`:"";p=s?"":b,g=s?b:"",f=typeof c=="number"?`calc(${this.arrowPadding}px - var(--arrow-padding-offset))`:""}else this.arrowPlacement==="center"?(g=typeof u=="number"?"calc(50% - var(--arrow-size-diagonal))":"",m=typeof c=="number"?"calc(50% - var(--arrow-size-diagonal))":""):(g=typeof u=="number"?`${u}px`:"",m=typeof c=="number"?`${c}px`:"");Object.assign(this.arrowEl.style,{top:m,right:p,bottom:f,left:g,[l]:"calc(var(--arrow-base-offset) - var(--arrow-size-diagonal))"})}}),requestAnimationFrame(()=>this.updateHoverBridge()),this.dispatchEvent(new _o)}render(){return _`
      <slot name="anchor" @slotchange=${this.handleAnchorChange}></slot>

      <span
        part="hover-bridge"
        class=${Pt({"popup-hover-bridge":!0,"popup-hover-bridge-visible":this.hoverBridge&&this.active})}
      ></span>

      <div
        popover="manual"
        part="popup"
        class=${Pt({popup:!0,"popup-active":this.active,"popup-fixed":!this.SUPPORTS_POPOVER,"popup-has-arrow":this.arrow})}
      >
        <slot></slot>
        ${this.arrow?_`<div part="arrow" class="arrow" role="presentation"></div>`:""}
      </div>
    `}};E.css=Po;d([N(".popup")],E.prototype,"popup",2);d([N(".arrow")],E.prototype,"arrowEl",2);d([h({attribute:!1,type:Boolean})],E.prototype,"SUPPORTS_POPOVER",2);d([h()],E.prototype,"anchor",2);d([h({type:Boolean,reflect:!0})],E.prototype,"active",2);d([h({reflect:!0})],E.prototype,"placement",2);d([h()],E.prototype,"boundary",2);d([h({type:Number})],E.prototype,"distance",2);d([h({type:Number})],E.prototype,"skidding",2);d([h({type:Boolean})],E.prototype,"arrow",2);d([h({attribute:"arrow-placement"})],E.prototype,"arrowPlacement",2);d([h({attribute:"arrow-padding",type:Number})],E.prototype,"arrowPadding",2);d([h({type:Boolean})],E.prototype,"flip",2);d([h({attribute:"flip-fallback-placements",converter:{fromAttribute:t=>t.split(" ").map(e=>e.trim()).filter(e=>e!==""),toAttribute:t=>t.join(" ")}})],E.prototype,"flipFallbackPlacements",2);d([h({attribute:"flip-fallback-strategy"})],E.prototype,"flipFallbackStrategy",2);d([h({type:Object})],E.prototype,"flipBoundary",2);d([h({attribute:"flip-padding",type:Number})],E.prototype,"flipPadding",2);d([h({type:Boolean})],E.prototype,"shift",2);d([h({type:Object})],E.prototype,"shiftBoundary",2);d([h({attribute:"shift-padding",type:Number})],E.prototype,"shiftPadding",2);d([h({attribute:"auto-size"})],E.prototype,"autoSize",2);d([h()],E.prototype,"sync",2);d([h({type:Object})],E.prototype,"autoSizeBoundary",2);d([h({attribute:"auto-size-padding",type:Number})],E.prototype,"autoSizePadding",2);d([h({attribute:"hover-bridge",type:Boolean})],E.prototype,"hoverBridge",2);E=d([H("wa-popup")],E);var Lo=z`
  :host {
    --primary-color: currentColor;
    --primary-opacity: 1;
    --secondary-color: currentColor;
    --secondary-opacity: 0.4;
    --rotate-angle: 0deg;

    box-sizing: content-box;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    vertical-align: -0.125em;
  }

  /* #region Canvas — the box the icon is centered within (mirrors Font Awesome's icon canvas). Orthogonal to font-size. */

  /* Fixed width (default): 1.25em × 1em (20 × 16px) */
  :host(:not([canvas])),
  :host([canvas='fixed']) {
    width: 1.25em;
    height: 1em;
    min-width: 1.25em; /* <-- this is what Safari respects for intrinsic */
    min-height: 1em;
  }

  /* Auto: hug the icon's width. \`auto-width\` is the deprecated alias for canvas="auto". */
  :host([canvas='auto']),
  :host([auto-width]:not([canvas])) {
    width: auto;
    height: 1em;
  }

  /* Square: 1.25em × 1.25em (20 × 20px) */
  :host([canvas='square']) {
    width: 1.25em;
    height: 1.25em;
    min-width: 1.25em;
    min-height: 1.25em;
  }

  /* Roomy: 1.5em × 1.5em (24 × 24px) */
  :host([canvas='roomy']) {
    width: 1.5em;
    height: 1.5em;
    min-width: 1.5em;
    min-height: 1.5em;
  }

  /* #endregion */

  svg {
    /* NOTE: Avoid setting fill here. A stylesheet rule beats SVG presentation attributes, breaking stroke-based
       libraries like Lucide (fill="none" stroke="currentColor") and attribute-based mutators (issue #1733). The default
       library applies fill="currentColor" in its mutator instead. */
    height: 1em;
    overflow: visible;
    width: auto;

    /* Sprite sheet svgs have no viewBox or width, so default to square instead of 300px */
    &:not([viewBox], [width]) {
      aspect-ratio: 1;
    }

    /* Duotone colors with path-specific opacity fallback */
    path[data-duotone-primary] {
      color: var(--primary-color);
      opacity: var(--path-opacity, var(--primary-opacity));
    }

    path[data-duotone-secondary] {
      color: var(--secondary-color);
      opacity: var(--path-opacity, var(--secondary-opacity));
    }
  }

  /* Rotation */
  :host([rotate]) {
    transform: rotate(var(--rotate-angle, 0deg));
  }

  /* Flipping */
  :host([flip='x']) {
    transform: scaleX(-1);
  }
  :host([flip='y']) {
    transform: scaleY(-1);
  }
  :host([flip='both']) {
    transform: scale(-1, -1);
  }

  /* Rotation and Flipping combined */
  :host([rotate][flip='x']) {
    transform: rotate(var(--rotate-angle, 0deg)) scaleX(-1);
  }
  :host([rotate][flip='y']) {
    transform: rotate(var(--rotate-angle, 0deg)) scaleY(-1);
  }
  :host([rotate][flip='both']) {
    transform: rotate(var(--rotate-angle, 0deg)) scale(-1, -1);
  }

  /* #region Animations — ported from Font Awesome 7.3 (--fa-* props mapped to wa-icon's --* names) */

  :host([animation='beat']) {
    animation-name: beat;
    animation-delay: var(--animation-delay, 0s);
    animation-direction: var(--animation-direction, normal);
    animation-duration: var(--animation-duration, 1s);
    animation-iteration-count: var(--animation-iteration-count, infinite);
    animation-timing-function: var(--animation-timing, ease-in-out);
  }

  :host([animation='bounce']) {
    animation-name: bounce;
    animation-delay: var(--animation-delay, 0s);
    animation-direction: var(--animation-direction, normal);
    animation-duration: var(--animation-duration, 1s);
    animation-iteration-count: var(--animation-iteration-count, infinite);
    animation-timing-function: var(--animation-timing, cubic-bezier(0.28, 0.84, 0.42, 1));
  }

  :host([animation='fade']) {
    animation-name: fade;
    animation-delay: var(--animation-delay, 0s);
    animation-direction: var(--animation-direction, normal);
    animation-duration: var(--animation-duration, 1s);
    animation-iteration-count: var(--animation-iteration-count, infinite);
    animation-timing-function: var(--animation-timing, ease-in-out);
  }

  :host([animation='beat-fade']) {
    animation-name: beat-fade;
    animation-delay: var(--animation-delay, 0s);
    animation-direction: var(--animation-direction, normal);
    animation-duration: var(--animation-duration, 1s);
    animation-iteration-count: var(--animation-iteration-count, infinite);
    animation-timing-function: var(--animation-timing, ease-in-out);
  }

  :host([animation='flip']) {
    animation-name: flip;
    animation-delay: var(--animation-delay, 0s);
    animation-direction: var(--animation-direction, normal);
    animation-duration: var(--animation-duration, 1.5s);
    animation-iteration-count: var(--animation-iteration-count, infinite);
    animation-timing-function: var(--animation-timing, ease-in-out);
  }

  :host([animation='flip-360']) {
    animation-name: flip-360;
    animation-delay: var(--animation-delay, 0s);
    animation-direction: var(--animation-direction, normal);
    animation-duration: var(--animation-duration, 1s);
    animation-iteration-count: var(--animation-iteration-count, infinite);
    animation-timing-function: var(--animation-timing, ease-in-out);
  }

  :host([animation='shake']) {
    animation-name: shake;
    animation-delay: var(--animation-delay, 0s);
    animation-direction: var(--animation-direction, normal);
    animation-duration: var(--animation-duration, 0.75s);
    animation-iteration-count: var(--animation-iteration-count, infinite);
    animation-timing-function: var(--animation-timing, ease-in-out);
  }

  :host([animation='spin']) {
    animation-name: spin;
    animation-delay: var(--animation-delay, 0s);
    animation-direction: var(--animation-direction, normal);
    animation-duration: var(--animation-duration, 2s);
    animation-iteration-count: var(--animation-iteration-count, infinite);
    animation-timing-function: var(--animation-timing, linear);
  }

  :host([animation='spin-pulse']) {
    animation-name: spin;
    animation-delay: var(--animation-delay, 0s);
    animation-direction: var(--animation-direction, normal);
    animation-duration: var(--animation-duration, 1s);
    animation-iteration-count: var(--animation-iteration-count, infinite);
    animation-timing-function: var(--animation-timing, steps(8));
  }

  /* spin-reverse is FA's reverse modifier expressed as a standalone value; reverse any spin via --animation-direction: reverse */
  :host([animation='spin-reverse']) {
    animation-name: spin;
    animation-delay: var(--animation-delay, 0s);
    animation-direction: var(--animation-direction, reverse);
    animation-duration: var(--animation-duration, 2s);
    animation-iteration-count: var(--animation-iteration-count, infinite);
    animation-timing-function: var(--animation-timing, linear);
  }

  :host([animation='spin-snap']) {
    animation-name: spin-snap;
    animation-delay: var(--animation-delay, 0s);
    animation-direction: var(--animation-direction, normal);
    animation-duration: var(--animation-duration, 3s);
    animation-iteration-count: var(--animation-iteration-count, infinite);
    animation-timing-function: var(--animation-timing, linear);
  }

  :host([animation='spin-snap-4']) {
    animation-name: spin-snap-4;
    animation-delay: var(--animation-delay, 0s);
    animation-direction: var(--animation-direction, normal);
    animation-duration: var(--animation-duration, 2.4s);
    animation-iteration-count: var(--animation-iteration-count, infinite);
    animation-timing-function: var(--animation-timing, linear);
  }

  :host([animation='spin-snap-8']) {
    animation-name: spin-snap-8;
    animation-delay: var(--animation-delay, 0s);
    animation-direction: var(--animation-direction, normal);
    animation-duration: var(--animation-duration, 4s);
    animation-iteration-count: var(--animation-iteration-count, infinite);
    animation-timing-function: var(--animation-timing, linear);
  }

  :host([animation='buzz']) {
    animation-name: buzz;
    animation-delay: var(--animation-delay, 0s);
    animation-direction: var(--animation-direction, normal);
    animation-duration: var(--animation-duration, 0.6s);
    animation-iteration-count: var(--animation-iteration-count, infinite);
    animation-timing-function: var(--animation-timing, linear);
  }

  :host([animation='wag']) {
    animation-name: wag;
    animation-delay: var(--animation-delay, 0s);
    animation-direction: var(--animation-direction, normal);
    animation-duration: var(--animation-duration, 0.9s);
    animation-iteration-count: var(--animation-iteration-count, infinite);
    animation-timing-function: var(--animation-timing, ease-out);
    transform-origin: bottom center;
  }

  :host([animation='float']) {
    animation-name: float;
    animation-delay: var(--animation-delay, 0s);
    animation-direction: var(--animation-direction, normal);
    animation-duration: var(--animation-duration, 3s);
    animation-iteration-count: var(--animation-iteration-count, infinite);
    animation-timing-function: var(--animation-timing, ease-in-out);
    will-change: transform;
  }

  :host([animation='swing']) {
    animation-name: swing;
    animation-delay: var(--animation-delay, 0s);
    animation-direction: var(--animation-direction, normal);
    animation-duration: var(--animation-duration, 1.2s);
    animation-iteration-count: var(--animation-iteration-count, infinite);
    animation-timing-function: var(--animation-timing, ease-out);
    transform-origin: top center;
  }

  :host([animation='jello']) {
    animation-name: jello;
    animation-delay: var(--animation-delay, 0s);
    animation-direction: var(--animation-direction, normal);
    animation-duration: var(--animation-duration, 0.9s);
    animation-iteration-count: var(--animation-iteration-count, infinite);
    animation-timing-function: var(--animation-timing, ease-out);
  }

  @media (prefers-reduced-motion: reduce) {
    :host([animation='beat']),
    :host([animation='bounce']),
    :host([animation='fade']),
    :host([animation='beat-fade']),
    :host([animation='flip']),
    :host([animation='flip-360']),
    :host([animation='shake']),
    :host([animation='spin']),
    :host([animation='spin-pulse']),
    :host([animation='spin-reverse']),
    :host([animation='spin-snap']),
    :host([animation='spin-snap-4']),
    :host([animation='spin-snap-8']),
    :host([animation='buzz']),
    :host([animation='wag']),
    :host([animation='float']),
    :host([animation='swing']),
    :host([animation='jello']) {
      animation: none !important;
      transition: none !important;
    }
  }

  /* #endregion */

  /* #region Keyframes — ported verbatim from Font Awesome 7.3 */

  @keyframes beat {
    0% {
      transform: scale(1);
    }
    25% {
      transform: scale(calc(1.25 * var(--beat-scale, 1.25)));
    }
    45% {
      transform: scale(calc(1.22 * var(--beat-scale, 1.22)));
    }
    65% {
      transform: scale(calc(1.25 * var(--beat-scale, 1.25)));
    }
    90% {
      transform: scale(1);
    }
  }

  @keyframes bounce {
    0% {
      transform: scale(1, 1) translateY(0);
      /* No fallback by design (ported from FA 7.3): the first segment uses the user's --animation-timing or the CSS
         initial ease, while the explicit cubic-beziers on later stops drive the bounce physics. */
      animation-timing-function: var(--animation-timing);
    }
    14% {
      transform: scale(var(--bounce-start-scale-x, 1.06), var(--bounce-start-scale-y, 0.94))
        translateY(var(--bounce-anticipation, 3px));
      animation-timing-function: cubic-bezier(0.33, 0, 0.66, 0.33);
    }
    32% {
      transform: scale(var(--bounce-jump-scale-x, 0.94), var(--bounce-jump-scale-y, 1.12))
        translateY(calc(-1 * var(--bounce-height, 0.5em)));
      animation-timing-function: cubic-bezier(0.33, 0.66, 0.66, 1);
    }
    52% {
      transform: scale(1, 1) translateY(calc(-1 * var(--bounce-height, 0.5em) * 1.1));
      animation-timing-function: cubic-bezier(0.5, 0, 1, 0.5);
    }
    70% {
      transform: scale(var(--bounce-land-scale-x, 1.06), var(--bounce-land-scale-y, 0.92)) translateY(0);
      animation-timing-function: cubic-bezier(0.33, 0.33, 0.66, 1);
    }
    85% {
      transform: scale(0.98, 1.04) translateY(calc(-2px * var(--bounce-rebound, 1)));
      animation-timing-function: cubic-bezier(0.33, 0, 0.66, 1);
    }
    100% {
      transform: scale(1, 1) translateY(0);
    }
  }

  @keyframes fade {
    0% {
      opacity: 1;
      transform: scale(1);
      animation-timing-function: cubic-bezier(0.2, 0, 0.4, 1);
    }
    40% {
      opacity: var(--fade-opacity, 0.4);
      transform: scale(0.98);
      animation-timing-function: cubic-bezier(0.4, 0, 0.6, 1);
    }
    100% {
      opacity: 1;
      transform: scale(1);
    }
  }

  @keyframes beat-fade {
    0% {
      opacity: var(--beat-fade-opacity, 0.4);
      transform: scale(1);
      animation-timing-function: cubic-bezier(0.2, 0, 0.4, 1);
    }
    25% {
      opacity: calc(var(--beat-fade-opacity, 0.4) + 0.4);
      transform: scale(var(--beat-fade-scale, 1.28));
      animation-timing-function: cubic-bezier(0.4, 0, 0.6, 1);
    }
    45% {
      opacity: 1;
      transform: scale(var(--beat-fade-scale, 1.25));
      animation-timing-function: cubic-bezier(0.4, 0, 0.2, 1);
    }
    65% {
      opacity: calc(var(--beat-fade-opacity, 0.4) + 0.4);
      transform: scale(var(--beat-fade-scale, 1.28));
      animation-timing-function: cubic-bezier(0.4, 0, 0.6, 1);
    }
    100% {
      opacity: var(--beat-fade-opacity, 0.4);
      transform: scale(1);
    }
  }

  @keyframes flip {
    0% {
      transform: perspective(2em) scale(1) rotate3d(var(--flip-x, 0), var(--flip-y, 1), var(--flip-z, 0), 0deg);
      animation-timing-function: cubic-bezier(0.2, 0, 0.4, 1);
    }
    8% {
      transform: perspective(2em) scale(var(--flip-anticipation-scale, 0.95))
        rotate3d(var(--flip-x, 0), var(--flip-y, 1), var(--flip-z, 0), 0deg);
      animation-timing-function: cubic-bezier(0.33, 0, 0.66, 0.33);
    }
    35% {
      transform: perspective(2em) scale(1)
        rotate3d(var(--flip-x, 0), var(--flip-y, 1), var(--flip-z, 0), calc(var(--flip-angle, -360deg) * 0.6));
      animation-timing-function: linear;
    }
    65% {
      transform: perspective(2em) scale(1)
        rotate3d(var(--flip-x, 0), var(--flip-y, 1), var(--flip-z, 0), calc(var(--flip-angle, -360deg) * 0.5));
      animation-timing-function: cubic-bezier(0.33, 0.66, 0.66, 1);
    }
    92% {
      transform: perspective(2em) scale(1)
        rotate3d(
          var(--flip-x, 0),
          var(--flip-y, 1),
          var(--flip-z, 0),
          calc(var(--flip-angle, -360deg) * var(--flip-overshoot, 1.04))
        );
      animation-timing-function: cubic-bezier(0.33, 0, 0.66, 1);
    }
    100% {
      transform: perspective(2em) scale(1)
        rotate3d(var(--flip-x, 0), var(--flip-y, 1), var(--flip-z, 0), var(--flip-angle, -360deg));
    }
  }

  @keyframes flip-360 {
    0% {
      transform: perspective(2em) scale(1) rotate3d(var(--flip-x, 0), var(--flip-y, 1), var(--flip-z, 0), 0deg);
      animation-timing-function: cubic-bezier(0.2, 0, 0.4, 1);
    }
    8% {
      transform: perspective(2em) scale(var(--flip-anticipation-scale, 0.95))
        rotate3d(var(--flip-x, 0), var(--flip-y, 1), var(--flip-z, 0), 0deg);
      animation-timing-function: cubic-bezier(0.33, 0, 0.66, 0.33);
    }
    50% {
      transform: perspective(2em) scale(1)
        rotate3d(var(--flip-x, 0), var(--flip-y, 1), var(--flip-z, 0), calc(var(--flip-angle, -360deg) * 0.6));
      animation-timing-function: cubic-bezier(0.33, 0.66, 0.66, 1);
    }
    80% {
      transform: perspective(2em) scale(1)
        rotate3d(
          var(--flip-x, 0),
          var(--flip-y, 1),
          var(--flip-z, 0),
          calc(var(--flip-angle, -360deg) * var(--flip-overshoot, 1.04))
        );
      animation-timing-function: cubic-bezier(0.33, 0, 0.66, 1);
    }
    100% {
      transform: perspective(2em) scale(1)
        rotate3d(var(--flip-x, 0), var(--flip-y, 1), var(--flip-z, 0), var(--flip-angle, -360deg));
    }
  }

  @keyframes shake {
    0% {
      transform: rotate(0deg);
      animation-timing-function: cubic-bezier(0.2, 0, 0.8, 1);
    }
    8% {
      transform: rotate(35deg) translateX(1px);
      animation-timing-function: cubic-bezier(0.3, 0, 0.7, 1);
    }
    20% {
      transform: rotate(-22deg) translateX(-1px);
      animation-timing-function: cubic-bezier(0.3, 0, 0.7, 1);
    }
    35% {
      transform: rotate(15deg) translateX(1px);
      animation-timing-function: cubic-bezier(0.3, 0, 0.7, 1);
    }
    50% {
      transform: rotate(-9deg);
      animation-timing-function: cubic-bezier(0.4, 0, 0.6, 1);
    }
    65% {
      transform: rotate(5deg);
      animation-timing-function: cubic-bezier(0.4, 0, 0.6, 1);
    }
    78% {
      transform: rotate(-3deg);
      animation-timing-function: cubic-bezier(0.4, 0, 0.6, 1);
    }
    90% {
      transform: rotate(1deg);
      animation-timing-function: cubic-bezier(0.4, 0, 0.2, 1);
    }
    100% {
      transform: rotate(0deg);
    }
  }

  @keyframes spin {
    0% {
      transform: rotate(0deg);
    }
    100% {
      transform: rotate(360deg);
    }
  }

  @keyframes spin-snap {
    0% {
      transform: rotate(0deg);
      animation-timing-function: cubic-bezier(0, 0, 0.2, 1);
    }
    12% {
      transform: rotate(60deg);
      animation-timing-function: cubic-bezier(0.8, 0, 1, 1);
    }
    16.67% {
      transform: rotate(60deg);
      animation-timing-function: cubic-bezier(0, 0, 0.2, 1);
    }
    28.67% {
      transform: rotate(120deg);
      animation-timing-function: cubic-bezier(0.8, 0, 1, 1);
    }
    33.33% {
      transform: rotate(120deg);
      animation-timing-function: cubic-bezier(0, 0, 0.2, 1);
    }
    45.33% {
      transform: rotate(180deg);
      animation-timing-function: cubic-bezier(0.8, 0, 1, 1);
    }
    50% {
      transform: rotate(180deg);
      animation-timing-function: cubic-bezier(0, 0, 0.2, 1);
    }
    62% {
      transform: rotate(240deg);
      animation-timing-function: cubic-bezier(0.8, 0, 1, 1);
    }
    66.67% {
      transform: rotate(240deg);
      animation-timing-function: cubic-bezier(0, 0, 0.2, 1);
    }
    78.67% {
      transform: rotate(300deg);
      animation-timing-function: cubic-bezier(0.8, 0, 1, 1);
    }
    83.33% {
      transform: rotate(300deg);
      animation-timing-function: cubic-bezier(0, 0, 0.2, 1);
    }
    95.33% {
      transform: rotate(360deg);
      animation-timing-function: cubic-bezier(0.8, 0, 1, 1);
    }
    100% {
      transform: rotate(360deg);
    }
  }

  @keyframes spin-snap-4 {
    0% {
      transform: rotate(0deg);
      animation-timing-function: cubic-bezier(0, 0, 0.2, 1);
    }
    15% {
      transform: rotate(90deg);
      animation-timing-function: cubic-bezier(0.8, 0, 1, 1);
    }
    25% {
      transform: rotate(90deg);
      animation-timing-function: cubic-bezier(0, 0, 0.2, 1);
    }
    40% {
      transform: rotate(180deg);
      animation-timing-function: cubic-bezier(0.8, 0, 1, 1);
    }
    50% {
      transform: rotate(180deg);
      animation-timing-function: cubic-bezier(0, 0, 0.2, 1);
    }
    65% {
      transform: rotate(270deg);
      animation-timing-function: cubic-bezier(0.8, 0, 1, 1);
    }
    75% {
      transform: rotate(270deg);
      animation-timing-function: cubic-bezier(0, 0, 0.2, 1);
    }
    90% {
      transform: rotate(360deg);
      animation-timing-function: cubic-bezier(0.8, 0, 1, 1);
    }
    100% {
      transform: rotate(360deg);
    }
  }

  @keyframes spin-snap-8 {
    0% {
      transform: rotate(0deg);
      animation-timing-function: cubic-bezier(0, 0, 0.2, 1);
    }
    9% {
      transform: rotate(45deg);
      animation-timing-function: cubic-bezier(0.8, 0, 1, 1);
    }
    12.5% {
      transform: rotate(45deg);
      animation-timing-function: cubic-bezier(0, 0, 0.2, 1);
    }
    21.5% {
      transform: rotate(90deg);
      animation-timing-function: cubic-bezier(0.8, 0, 1, 1);
    }
    25% {
      transform: rotate(90deg);
      animation-timing-function: cubic-bezier(0, 0, 0.2, 1);
    }
    34% {
      transform: rotate(135deg);
      animation-timing-function: cubic-bezier(0.8, 0, 1, 1);
    }
    37.5% {
      transform: rotate(135deg);
      animation-timing-function: cubic-bezier(0, 0, 0.2, 1);
    }
    46.5% {
      transform: rotate(180deg);
      animation-timing-function: cubic-bezier(0.8, 0, 1, 1);
    }
    50% {
      transform: rotate(180deg);
      animation-timing-function: cubic-bezier(0, 0, 0.2, 1);
    }
    59% {
      transform: rotate(225deg);
      animation-timing-function: cubic-bezier(0.8, 0, 1, 1);
    }
    62.5% {
      transform: rotate(225deg);
      animation-timing-function: cubic-bezier(0, 0, 0.2, 1);
    }
    71.5% {
      transform: rotate(270deg);
      animation-timing-function: cubic-bezier(0.8, 0, 1, 1);
    }
    75% {
      transform: rotate(270deg);
      animation-timing-function: cubic-bezier(0, 0, 0.2, 1);
    }
    84% {
      transform: rotate(315deg);
      animation-timing-function: cubic-bezier(0.8, 0, 1, 1);
    }
    87.5% {
      transform: rotate(315deg);
      animation-timing-function: cubic-bezier(0, 0, 0.2, 1);
    }
    96.5% {
      transform: rotate(360deg);
      animation-timing-function: cubic-bezier(0.8, 0, 1, 1);
    }
    100% {
      transform: rotate(360deg);
    }
  }

  @keyframes buzz {
    0% {
      transform: translateX(0) rotate(0deg);
      animation-timing-function: cubic-bezier(0.1, 0, 0.9, 1);
    }
    5% {
      transform: translateX(var(--buzz-distance, 4px)) rotate(0.5deg);
    }
    10% {
      transform: translateX(calc(-1 * var(--buzz-distance, 4px))) rotate(-0.5deg);
    }
    15% {
      transform: translateX(var(--buzz-distance, 4px)) rotate(0.3deg);
    }
    20% {
      transform: translateX(calc(-1 * var(--buzz-distance, 4px))) rotate(-0.3deg);
    }
    25% {
      transform: translateX(calc(var(--buzz-distance, 4px) * 0.7)) rotate(0.2deg);
    }
    30% {
      transform: translateX(calc(-1 * var(--buzz-distance, 4px) * 0.7)) rotate(-0.2deg);
    }
    35% {
      transform: translateX(calc(var(--buzz-distance, 4px) * 0.4)) rotate(0.1deg);
    }
    40% {
      transform: translateX(0) rotate(0deg);
    }
    100% {
      transform: translateX(0) rotate(0deg);
    }
  }

  @keyframes wag {
    0% {
      transform: rotate(0deg);
      animation-timing-function: cubic-bezier(0.2, 0, 0.6, 1);
    }
    12% {
      transform: rotate(var(--wag-angle, 12deg));
      animation-timing-function: cubic-bezier(0.4, 0, 0.2, 1);
    }
    24% {
      transform: rotate(2deg);
      animation-timing-function: cubic-bezier(0.2, 0, 0.6, 1);
    }
    36% {
      transform: rotate(calc(var(--wag-angle, 12deg) * 0.85));
      animation-timing-function: cubic-bezier(0.4, 0, 0.2, 1);
    }
    48% {
      transform: rotate(1deg);
      animation-timing-function: cubic-bezier(0.2, 0, 0.6, 1);
    }
    58% {
      transform: rotate(calc(var(--wag-angle, 12deg) * 0.6));
      animation-timing-function: cubic-bezier(0.4, 0, 0.2, 1);
    }
    68% {
      transform: rotate(0deg);
    }
    100% {
      transform: rotate(0deg);
    }
  }

  @keyframes float {
    0% {
      transform: translateY(0) translateX(0) rotate(0deg)
        scale(var(--float-squash-x, 1.02), var(--float-squash-y, 0.98));
      animation-timing-function: cubic-bezier(0.33, 0, 0.66, 0.33);
    }
    15% {
      transform: translateY(calc(-0.4 * var(--float-height, 6px))) translateX(var(--float-drift, 1px))
        rotate(var(--float-tilt, 1deg)) scale(1, 1);
      animation-timing-function: cubic-bezier(0.33, 0.66, 0.66, 1);
    }
    35% {
      transform: translateY(calc(-1 * var(--float-height, 6px))) translateX(0) rotate(0deg)
        scale(var(--float-stretch-x, 0.98), var(--float-stretch-y, 1.03));
      animation-timing-function: cubic-bezier(0.5, 0, 0.5, 0);
    }
    50% {
      transform: translateY(calc(-0.92 * var(--float-height, 6px))) translateX(calc(-0.5 * var(--float-drift, 1px)))
        rotate(calc(-0.5 * var(--float-tilt, 1deg))) scale(0.995, 1.01);
      animation-timing-function: cubic-bezier(0.33, 0, 0.66, 0.33);
    }
    70% {
      transform: translateY(calc(-0.3 * var(--float-height, 6px))) translateX(calc(-1 * var(--float-drift, 1px)))
        rotate(calc(-1 * var(--float-tilt, 1deg))) scale(1, 1);
      animation-timing-function: cubic-bezier(0.33, 0.66, 0.66, 1);
    }
    90% {
      transform: translateY(calc(0.05 * var(--float-height, 6px))) translateX(0) rotate(0deg)
        scale(var(--float-squash-x, 1.02), var(--float-squash-y, 0.98));
      animation-timing-function: cubic-bezier(0.33, 0, 0.66, 1);
    }
    100% {
      transform: translateY(0) translateX(0) rotate(0deg)
        scale(var(--float-squash-x, 1.02), var(--float-squash-y, 0.98));
    }
  }

  @keyframes swing {
    0% {
      transform: rotate(0deg);
      animation-timing-function: cubic-bezier(0.2, 0, 0.8, 1);
    }
    8% {
      transform: rotate(var(--swing-angle, 22deg));
      animation-timing-function: cubic-bezier(0.3, 0, 0.7, 1);
    }
    18% {
      transform: rotate(calc(-1 * var(--swing-angle, 22deg) * 0.85));
      animation-timing-function: cubic-bezier(0.3, 0, 0.7, 1);
    }
    28% {
      transform: rotate(calc(var(--swing-angle, 22deg) * 0.65));
      animation-timing-function: cubic-bezier(0.35, 0, 0.65, 1);
    }
    38% {
      transform: rotate(calc(-1 * var(--swing-angle, 22deg) * 0.45));
      animation-timing-function: cubic-bezier(0.4, 0, 0.6, 1);
    }
    48% {
      transform: rotate(calc(var(--swing-angle, 22deg) * 0.25));
      animation-timing-function: cubic-bezier(0.4, 0, 0.6, 1);
    }
    56% {
      transform: rotate(calc(-1 * var(--swing-angle, 22deg) * 0.1));
      animation-timing-function: cubic-bezier(0.4, 0, 0.6, 1);
    }
    64% {
      transform: rotate(0deg);
    }
    100% {
      transform: rotate(0deg);
    }
  }

  @keyframes jello {
    0% {
      transform: scale(1, 1);
      animation-timing-function: cubic-bezier(0.2, 0, 0.8, 1);
    }
    12% {
      transform: scale(var(--jello-scale-x, 1.15), calc(2 - var(--jello-scale-x, 1.15)));
      animation-timing-function: cubic-bezier(0.3, 0, 0.7, 1);
    }
    24% {
      transform: scale(calc(2 - var(--jello-scale-y, 1.12)), var(--jello-scale-y, 1.12));
      animation-timing-function: cubic-bezier(0.3, 0, 0.7, 1);
    }
    36% {
      transform: scale(
        calc(1 + (var(--jello-scale-x, 1.15) - 1) * 0.5),
        calc(2 - (1 + (var(--jello-scale-x, 1.15) - 1) * 0.5))
      );
      animation-timing-function: cubic-bezier(0.4, 0, 0.6, 1);
    }
    48% {
      transform: scale(
        calc(2 - (1 + (var(--jello-scale-y, 1.12) - 1) * 0.3)),
        calc(1 + (var(--jello-scale-y, 1.12) - 1) * 0.3)
      );
      animation-timing-function: cubic-bezier(0.4, 0, 0.6, 1);
    }
    58% {
      transform: scale(1.02, 0.98);
      animation-timing-function: cubic-bezier(0.4, 0, 0.2, 1);
    }
    68% {
      transform: scale(1, 1);
    }
    100% {
      transform: scale(1, 1);
    }
  }

  /* #endregion */
`;var Fn=document.currentScript.dataset.icons,Do=t=>({name:t,resolver:e=>`${Fn}#${e}`,spriteSheet:!0}),Io=Do("default"),Mo=Do("system");var ui="";function No(){return ui||(ui=document.querySelector("[data-fa-family]")?.getAttribute("data-fa-family")||"classic"),ui}var jn=[Io,Mo],Bo=new Set;function Uo(t){Bo.add(t)}function Ho(t){Bo.delete(t)}function Me(t){return jn.find(e=>e.name===t)}var qo=class extends Event{constructor(){super("wa-error",{bubbles:!0,cancelable:!1,composed:!0})}};var Wo=class extends Event{constructor(){super("wa-load",{bubbles:!0,cancelable:!1,composed:!0})}};var{I:vl}=Ui;var Vo=(t,e)=>e===void 0?t?._$litType$!==void 0:t?._$litType$===e;var ne=Symbol(),Ne=Symbol(),mi,hi=new Map,L=class extends I{constructor(){super(...arguments),this.svg=null,this.autoWidth=!1,this.swapOpacity=!1,this.label="",this.library="default",this.rotate=0,this.resolveIcon=async(t,e)=>{let i;if(e?.spriteSheet){this.hasUpdated||await this.updateComplete,this.svg=_`<svg part="svg">
        <use part="use" href="${t}"></use>
      </svg>`,await this.updateComplete;let o=this.shadowRoot.querySelector("[part='svg']");return typeof e.mutator=="function"&&e.mutator(o,this),this.svg}try{if(i=await fetch(t,{mode:"cors"}),!i.ok)return i.status===410?ne:Ne}catch{return Ne}try{let o=document.createElement("div");o.innerHTML=await i.text();let n=o.firstElementChild;if(n?.tagName?.toLowerCase()!=="svg")return ne;mi||(mi=new DOMParser);let a=mi.parseFromString(n.outerHTML,"text/html").body.querySelector("svg");return a?(a.part.add("svg"),document.adoptNode(a)):ne}catch{return ne}}}connectedCallback(){super.connectedCallback(),Uo(this)}firstUpdated(t){super.firstUpdated(t),this.hasAttribute("rotate")&&this.style.setProperty("--rotate-angle",`${this.rotate}deg`),this.setIcon()}disconnectedCallback(){super.disconnectedCallback(),Ho(this)}async getIconSource(){let t=Me(this.library),e=this.family||No();if(this.name&&t){let i=this.canvas==="auto"||this.autoWidth,o;try{o=await t.resolver(this.name,e,this.variant,i)}catch{o=void 0}return{url:o,fromLibrary:!0}}return{url:this.src,fromLibrary:!1}}handleLabelChange(){typeof this.label=="string"&&this.label.length>0?(this.setAttribute("role","img"),this.setAttribute("aria-label",this.label),this.removeAttribute("aria-hidden")):(this.removeAttribute("role"),this.removeAttribute("aria-label"),this.setAttribute("aria-hidden","true"))}async setIcon(){let{url:t,fromLibrary:e}=await this.getIconSource(),i=e?Me(this.library):void 0;if(!t){this.svg=null;return}let o=hi.get(t);o||(o=this.resolveIcon(t,i),hi.set(t,o));let n=await o;n===Ne&&hi.delete(t);let r=await this.getIconSource();if(t===r.url){if(Vo(n)){this.svg=n;return}switch(n){case Ne:case ne:this.svg=null,this.dispatchEvent(new qo);break;default:this.svg=n.cloneNode(!0),i?.mutator?.(this.svg,this),this.dispatchEvent(new Wo)}}}willUpdate(t){return this.style||this.setStyleProperty("--rotate-angle",`${this.rotate}deg`),super.willUpdate(t)}updated(t){super.updated(t);let e=Me(this.library);this.hasAttribute("rotate")&&this.style.setProperty("--rotate-angle",`${this.rotate}deg`);let i=this.shadowRoot?.querySelector("svg");i&&e?.mutator?.(i,this)}render(){return this.hasUpdated?this.svg:_`<svg part="svg" width="16" height="16" viewBox="0 0 16 16"></svg>`}};L.css=Lo;d([xt()],L.prototype,"svg",2);d([h({reflect:!0})],L.prototype,"name",2);d([h({reflect:!0})],L.prototype,"family",2);d([h({reflect:!0})],L.prototype,"variant",2);d([h({reflect:!0})],L.prototype,"canvas",2);d([h({attribute:"auto-width",type:Boolean,reflect:!0})],L.prototype,"autoWidth",2);d([h({attribute:"swap-opacity",type:Boolean,reflect:!0})],L.prototype,"swapOpacity",2);d([h()],L.prototype,"src",2);d([h()],L.prototype,"label",2);d([h({reflect:!0})],L.prototype,"library",2);d([h({type:Number,reflect:!0})],L.prototype,"rotate",2);d([h({type:String,reflect:!0})],L.prototype,"flip",2);d([h({type:String,reflect:!0})],L.prototype,"animation",2);d([U("label")],L.prototype,"handleLabelChange",1);d([U(["family","name","library","variant","src","autoWidth","canvas","swapOpacity"],{waitUntilFirstUpdate:!0})],L.prototype,"setIcon",1);L=d([H("wa-icon")],L);var Fo=class{constructor(t,e){this.element=t,this.callback=e}start(...t){if(!!1){this.observer??(this.observer=new ResizeObserver(()=>this.check())),this.observer.observe(this.element);for(let e of t)this.observer.observe(e);this.initialCheckHandle??(this.initialCheckHandle=requestAnimationFrame(()=>{this.initialCheckHandle=void 0,this.check()}))}}stop(){this.initialCheckHandle!==void 0&&(cancelAnimationFrame(this.initialCheckHandle),this.initialCheckHandle=void 0),this.observer?.disconnect()}check(){this.callback(this.element.getClientRects().length>0)}};function jo(t,e){let i=e.getBoundingClientRect();return t.clientX>=i.left&&t.clientX<=i.right&&t.clientY>=i.top&&t.clientY<=i.bottom}var pi=new Set;function Xn(){let t=document.documentElement.clientWidth;return Math.abs(window.innerWidth-t)}function Yn(){let t=Number(getComputedStyle(document.body).paddingRight.replace(/px/,""));return isNaN(t)||!t?0:t}function Be(t){if(pi.add(t),!document.documentElement.classList.contains("wa-scroll-lock")){let e=Xn()+Yn(),i=getComputedStyle(document.documentElement).scrollbarGutter,o=i;(!o||o==="auto")&&(o="stable"),e<2&&(o=i||""),document.documentElement.style.setProperty("--wa-scroll-lock-gutter",o),document.documentElement.classList.add("wa-scroll-lock"),document.documentElement.style.setProperty("--wa-scroll-lock-size",`${e}px`)}}function Ue(t){pi.delete(t),pi.size===0&&(document.documentElement.classList.remove("wa-scroll-lock"),document.documentElement.style.removeProperty("--wa-scroll-lock-size"))}function Xo(t){return t.split(" ").map(e=>e.trim()).filter(e=>e!=="")}var Yo=z`
  :host {
    --width: 31rem;
    --spacing: var(--wa-space-l);
    --backdrop-color: var(--wa-color-overlay-modal);
    --backdrop-filter: none;
    --show-duration: var(--wa-transition-normal);
    --hide-duration: var(--wa-transition-normal);

    display: none;
  }

  :host([open]) {
    display: block;
  }

  .dialog {
    display: flex;
    flex-direction: column;
    top: 0;
    right: 0;
    bottom: 0;
    left: 0;
    width: var(--width);
    max-width: calc(100% - var(--wa-space-2xl));
    max-height: calc(100% - var(--wa-space-2xl));
    color: inherit;
    background-color: var(--wa-color-surface-raised);
    border-radius: var(--wa-panel-border-radius);
    border: none;
    box-shadow: var(--wa-shadow-l);
    padding: 0;
    margin: auto;

    &.show {
      animation: show-dialog var(--show-duration) ease;

      &::backdrop {
        animation: show-backdrop var(--show-duration, 200ms) ease;
      }
    }

    &.hide {
      animation: show-dialog var(--hide-duration) ease reverse;

      &::backdrop {
        animation: show-backdrop var(--hide-duration, 200ms) ease reverse;
      }
    }

    &.pulse {
      animation: pulse 250ms ease;
    }
  }

  .dialog:focus {
    outline: none;
  }

  /* Ensure there's enough vertical padding for phones that don't update vh when chrome appears (e.g. iPhone) */
  @media screen and (max-width: 420px) {
    .dialog {
      max-height: 80vh;
    }
  }

  .open {
    display: flex;
    opacity: 1;
  }

  .header {
    flex: 0 0 auto;
    display: flex;
    flex-wrap: nowrap;

    padding-inline-start: var(--spacing);
    padding-block-end: 0;

    /* Subtract the close button's padding so that the X is visually aligned with the edges of the dialog content */
    padding-inline-end: calc(var(--spacing) - var(--wa-form-control-padding-block));
    padding-block-start: calc(var(--spacing) - var(--wa-form-control-padding-block));
  }

  .title {
    align-self: center;
    flex: 1 1 auto;
    font-family: inherit;
    font-size: var(--wa-font-size-l);
    font-weight: var(--wa-font-weight-heading);
    line-height: var(--wa-line-height-condensed);
    margin: 0;
  }

  .header-actions {
    align-self: start;
    display: flex;
    flex-shrink: 0;
    flex-wrap: wrap;
    justify-content: end;
    gap: var(--wa-space-2xs);
    padding-inline-start: var(--spacing);
  }

  .header-actions wa-button,
  .header-actions ::slotted(wa-button) {
    flex: 0 0 auto;
    display: flex;
    align-items: center;
  }

  .body {
    flex: 1 1 auto;
    display: block;
    padding: var(--spacing);
    overflow: auto;
    -webkit-overflow-scrolling: touch;

    &:focus {
      outline: none;
    }

    &:focus-visible {
      outline: var(--wa-focus-ring);
      outline-offset: var(--wa-focus-ring-offset);
    }
  }

  .footer {
    flex: 0 0 auto;
    display: flex;
    flex-wrap: wrap;
    gap: var(--wa-space-xs);
    justify-content: end;
    padding: var(--spacing);
    padding-block-start: 0;
  }

  .footer ::slotted(wa-button:not(:first-of-type)) {
    margin-inline-start: var(--wa-spacing-xs);
  }

  .dialog::backdrop {
    /*
      NOTE: the ::backdrop element doesn't inherit properly in Safari yet, but it will in 17.4! At that time, we can
      remove the fallback values here.
    */
    background-color: var(--backdrop-color, rgb(0 0 0 / 0.25));
    backdrop-filter: var(--backdrop-filter);
  }

  @keyframes pulse {
    0% {
      scale: 1;
    }
    50% {
      scale: 1.02;
    }
    100% {
      scale: 1;
    }
  }

  @keyframes show-dialog {
    from {
      opacity: 0;
      scale: 0.8;
    }
    to {
      opacity: 1;
      scale: 1;
    }
  }

  @keyframes show-backdrop {
    from {
      opacity: 0;
    }
    to {
      opacity: 1;
    }
  }

  @media (forced-colors: active) {
    .dialog {
      border: solid 1px white;
    }
  }
`;var F=class extends I{constructor(){super(...arguments),this.localize=new Q(this),this.hasSlotController=new Mt(this,"footer","header-actions","label"),this.renderedWatcher=new Fo(this,t=>this.handleRenderedChange(t)),this.open=!1,this.label="",this.withoutHeader=!1,this.lightDismiss=!1,this.withFooter=!1,this.withLabel=!1,this.handleDocumentKeyDown=t=>{t.key==="Escape"&&this.open&&Xt(this)&&(t.preventDefault(),t.stopPropagation(),this.requestClose(this.dialog))}}firstUpdated(t){super.firstUpdated(t),this.open&&(this.addOpenListeners(),this.dialog.showModal(),Be(this),this.renderedWatcher.start(this.dialog))}disconnectedCallback(){super.disconnectedCallback(),this.renderedWatcher.stop(),Ue(this),this.removeOpenListeners()}async requestClose(t){let e=new be({source:t});if(this.dispatchEvent(e),e.defaultPrevented){this.open=!0,Y(this.dialog,"pulse");return}this.removeOpenListeners(),await Y(this.dialog,"hide"),this.open=!1,this.dialog.close(),Ue(this),this.renderedWatcher.stop();let i=this.originalTrigger;typeof i?.focus=="function"&&setTimeout(()=>i.focus()),this.dispatchEvent(new ve)}addOpenListeners(){document.addEventListener("keydown",this.handleDocumentKeyDown),ye(this)}removeOpenListeners(){document.removeEventListener("keydown",this.handleDocumentKeyDown),Tt(this)}handleDialogCancel(t){t.preventDefault(),!this.dialog.classList.contains("hide")&&t.target===this.dialog&&Xt(this)&&this.requestClose(this.dialog)}handleDialogClick(t){let i=t.target.closest('[data-dialog="close"]');i&&(t.stopPropagation(),this.requestClose(i))}async handleDialogPointerDown(t){t.target===this.dialog&&!jo(t,this.dialog)&&(this.lightDismiss?this.requestClose(this.dialog):await Y(this.dialog,"pulse"))}handleRenderedChange(t){if(!this.open){this.renderedWatcher.stop();return}!t&&this.dialog.open?(this.removeOpenListeners(),this.dialog.close(),Ue(this)):t&&!this.dialog.open&&(this.addOpenListeners(),this.dialog.showModal(),Be(this))}handleOpenChange(){this.open&&!this.dialog.open?this.show():!this.open&&this.dialog.open?(this.open=!0,this.requestClose(this.dialog)):this.open||this.renderedWatcher.stop()}async show(){let t=new ge;if(this.dispatchEvent(t),t.defaultPrevented){this.open=!1;return}this.addOpenListeners(),this.originalTrigger=document.activeElement,this.open=!0,this.dialog.showModal(),Be(this),this.renderedWatcher.start(this.dialog),requestAnimationFrame(()=>{let e=this.querySelector("[autofocus]");e&&typeof e.focus=="function"?e.focus():this.dialog.focus()}),await Y(this.dialog,"show"),this.dispatchEvent(new we)}render(){let t=!this.withoutHeader,e=this.hasSlotController.test("footer","withFooter"),i=this.label.length>0||this.hasSlotController.test("label","withLabel");return _`
      <dialog
        part="dialog"
        aria-labelledby=${T(t&&i?"title":void 0)}
        aria-label=${T(!t&&this.label?this.label:void 0)}
        class=${Pt({dialog:!0,open:this.open})}
        @cancel=${this.handleDialogCancel}
        @click=${this.handleDialogClick}
        @pointerdown=${this.handleDialogPointerDown}
      >
        ${t?_`
              <div part="header" class="header">
                <h2 part="title" class="title" id="title">
                  <!-- If there's no label, use an invisible character to prevent the header from collapsing -->
                  <slot name="label"> ${this.label.length>0?this.label:"​"} </slot>
                </h2>
                <div part="header-actions" class="header-actions">
                  <slot name="header-actions"></slot>
                  <wa-button
                    part="close-button"
                    exportparts="base:close-button__base, button:close-button__button"
                    class="close"
                    appearance="plain"
                    @click="${o=>this.requestClose(o.target)}"
                  >
                    <wa-icon
                      name="xmark"
                      label=${this.localize.term("close")}
                      library="system"
                      variant="solid"
                    ></wa-icon>
                  </wa-button>
                </div>
              </div>
            `:""}

        <div part="body" class="body"><slot></slot></div>

        <!-- Use a hidden element so we still get "slotchange" events. -->
        <div part="footer" class="footer" ?hidden=${!e}>
          <slot name="footer"></slot>
        </div>
      </dialog>
    `}};F.css=Yo;d([N(".dialog")],F.prototype,"dialog",2);d([h({type:Boolean,reflect:!0})],F.prototype,"open",2);d([h({reflect:!0})],F.prototype,"label",2);d([h({attribute:"without-header",type:Boolean,reflect:!0})],F.prototype,"withoutHeader",2);d([h({attribute:"light-dismiss",type:Boolean})],F.prototype,"lightDismiss",2);d([h({attribute:"with-footer",type:Boolean})],F.prototype,"withFooter",2);d([h({attribute:"with-label",type:Boolean})],F.prototype,"withLabel",2);d([U("open",{waitUntilFirstUpdate:!0})],F.prototype,"handleOpenChange",1);F=d([H("wa-dialog")],F);document.addEventListener("click",t=>{let e=t.target.closest("[data-dialog]");if(e instanceof Element){let[i,o]=Xo(e.getAttribute("data-dialog")||"");if(i==="open"&&o?.length){let r=e.getRootNode().getElementById(o);r?.localName==="wa-dialog"?r.open=!0:console.warn(`A dialog with an ID of "${o}" could not be found in this document.`)}}}),document.addEventListener("pointerdown",()=>{});var Ko=()=>({checkValidity(t){let e=t.input,i={message:"",isValid:!0,invalidKeys:[]};if(!e)return i;let o=!0;if("checkValidity"in e&&(o=e.checkValidity()),o)return i;if(i.isValid=!1,"validationMessage"in e&&(i.message=e.validationMessage),!("validity"in e))return i.invalidKeys.push("customError"),i;for(let n in e.validity){if(n==="valid")continue;let r=n;e.validity[r]&&i.invalidKeys.push(r)}return i}});var He=class extends Event{constructor(){super("wa-invalid",{bubbles:!0,cancelable:!1,composed:!0})}};var Kn=()=>({observedAttributes:["custom-error"],checkValidity(t){let e={message:"",isValid:!0,invalidKeys:[]};return t.customError&&(e.message=t.customError,e.isValid=!1,e.invalidKeys=["customError"]),e}}),tt=class extends I{constructor(){super(),this.name=null,this.disabled=!1,this.required=!1,this.assumeInteractionOn=["input"],this.validators=[],this.valueHasChanged=!1,this.hasInteracted=!1,this.customError=null,this.emittedEvents=[],this.emitInvalid=t=>{t.target===this&&(this.hasInteracted=!0,this.dispatchEvent(new He))},this.handleInteraction=t=>{let e=this.emittedEvents;e.includes(t.type)||e.push(t.type),e.length===this.assumeInteractionOn?.length&&(this.hasInteracted=!0)},"addEventListener"in this&&this.addEventListener("invalid",this.emitInvalid)}static get validators(){return[Kn()]}static get observedAttributes(){let t=new Set(super.observedAttributes||[]);for(let e of this.validators)if(e.observedAttributes)for(let i of e.observedAttributes)t.add(i);return[...t]}connectedCallback(){super.connectedCallback(),this.didSSR&&!this.hasUpdated?this.updateComplete.then(()=>{this.updateValidity()}):this.updateValidity(),this.assumeInteractionOn.forEach(t=>{this.addEventListener?.(t,this.handleInteraction)})}firstUpdated(...t){super.firstUpdated(...t),this.updateValidity()}willUpdate(t){if(!!1&&t.has("customError")&&(this.customError||(this.customError=null),this.setCustomValidity(this.customError||"")),t.has("value")||t.has("disabled")||t.has("defaultValue")){let e=this.value;this.updateFormValue(e)}t.has("disabled")&&(this.customStates.set("disabled",this.disabled),(this.hasAttribute("disabled")||!!1&&!this.matches(":disabled"))&&this.toggleAttribute("disabled",this.disabled)),super.willUpdate(t),this.didSSR&&!this.hasUpdated?this.updateComplete.then(()=>this.updateValidity()):this.updateValidity()}updateFormValue(t){if(Array.isArray(t)){if(this.name){let e=new FormData;for(let i of t)e.append(this.name,i);this.setValue(e,e)}}else this.setValue(t,t)}get labels(){return this.internals.labels}getForm(){return this.internals.form}set form(t){t?this.setAttribute("form",t):this.removeAttribute("form")}get form(){return this.internals.form}get validity(){return this.internals.validity}get willValidate(){return this.internals.willValidate}get validationMessage(){return this.internals.validationMessage}checkValidity(){return this.updateValidity(),this.internals.checkValidity()}reportValidity(){return this.updateValidity(),this.hasInteracted=!0,this.internals.reportValidity()}get validationTarget(){return this.input||void 0}setValidity(...t){let e=t[0],i=t[1],o=t[2];o||(o=this.validationTarget),this.internals.setValidity(e,i,o||void 0),this.requestUpdate("validity"),this.setCustomStates()}setCustomStates(){let t=!!this.required,e=this.internals.validity.valid,i=this.hasInteracted;this.customStates.set("required",t),this.customStates.set("optional",!t),this.customStates.set("invalid",!e),this.customStates.set("valid",e),this.customStates.set("user-invalid",!e&&i),this.customStates.set("user-valid",e&&i)}setCustomValidity(t){if(!t){this.customError=null,this.setValidity({});return}this.customError=t,this.setValidity({customError:!0},t,this.validationTarget)}formResetCallback(){this.resetValidity(),this.hasInteracted=!1,this.valueHasChanged=!1,this.emittedEvents=[],this.updateValidity()}formDisabledCallback(t){this.disabled=t,this.updateValidity()}formStateRestoreCallback(t,e){this.didSSR&&!this.hasUpdated?this.updateComplete.then(()=>{this.value=t,e==="restore"&&this.resetValidity(),this.updateValidity()}):(this.value=t,e==="restore"&&this.resetValidity(),this.updateValidity())}setValue(...t){let[e,i]=t;this.internals.setFormValue(e,i)}get allValidators(){let t=this.constructor.validators||[],e=this.validators||[];return[...t,...e]}resetValidity(){this.setCustomValidity(""),this.setValidity({})}updateValidity(){if(this.disabled||this.hasAttribute("disabled")||!this.willValidate){this.resetValidity();return}let t=this.allValidators;if(!t?.length)return;let e={customError:!!this.customError},i=this.validationTarget||this.input||void 0,o="";for(let n of t){let{isValid:r,message:a,invalidKeys:s}=n.checkValidity(this);r||(o||(o=a),s?.length>=0&&s.forEach(l=>e[l]=!0))}o||(o=this.validationMessage),this.setValidity(e,o,i)}};tt.formAssociated=!0;d([h({reflect:!0})],tt.prototype,"name",2);d([h({type:Boolean})],tt.prototype,"disabled",2);d([h({state:!0,attribute:!1})],tt.prototype,"valueHasChanged",2);d([h({state:!0,attribute:!1})],tt.prototype,"hasInteracted",2);d([h({attribute:"custom-error",reflect:!0})],tt.prototype,"customError",2);d([h({attribute:!1,state:!0,type:Object})],tt.prototype,"validity",1);var Go=z`
  :where(:root),
  .wa-neutral,
  :host([variant='neutral']) {
    --wa-color-fill-loud: var(--wa-color-neutral-fill-loud);
    --wa-color-fill-normal: var(--wa-color-neutral-fill-normal);
    --wa-color-fill-quiet: var(--wa-color-neutral-fill-quiet);
    --wa-color-border-loud: var(--wa-color-neutral-border-loud);
    --wa-color-border-normal: var(--wa-color-neutral-border-normal);
    --wa-color-border-quiet: var(--wa-color-neutral-border-quiet);
    --wa-color-on-loud: var(--wa-color-neutral-on-loud);
    --wa-color-on-normal: var(--wa-color-neutral-on-normal);
    --wa-color-on-quiet: var(--wa-color-neutral-on-quiet);
  }

  .wa-brand,
  :host([variant='brand']) {
    --wa-color-fill-loud: var(--wa-color-brand-fill-loud);
    --wa-color-fill-normal: var(--wa-color-brand-fill-normal);
    --wa-color-fill-quiet: var(--wa-color-brand-fill-quiet);
    --wa-color-border-loud: var(--wa-color-brand-border-loud);
    --wa-color-border-normal: var(--wa-color-brand-border-normal);
    --wa-color-border-quiet: var(--wa-color-brand-border-quiet);
    --wa-color-on-loud: var(--wa-color-brand-on-loud);
    --wa-color-on-normal: var(--wa-color-brand-on-normal);
    --wa-color-on-quiet: var(--wa-color-brand-on-quiet);
  }

  .wa-success,
  :host([variant='success']) {
    --wa-color-fill-loud: var(--wa-color-success-fill-loud);
    --wa-color-fill-normal: var(--wa-color-success-fill-normal);
    --wa-color-fill-quiet: var(--wa-color-success-fill-quiet);
    --wa-color-border-loud: var(--wa-color-success-border-loud);
    --wa-color-border-normal: var(--wa-color-success-border-normal);
    --wa-color-border-quiet: var(--wa-color-success-border-quiet);
    --wa-color-on-loud: var(--wa-color-success-on-loud);
    --wa-color-on-normal: var(--wa-color-success-on-normal);
    --wa-color-on-quiet: var(--wa-color-success-on-quiet);
  }

  .wa-warning,
  :host([variant='warning']) {
    --wa-color-fill-loud: var(--wa-color-warning-fill-loud);
    --wa-color-fill-normal: var(--wa-color-warning-fill-normal);
    --wa-color-fill-quiet: var(--wa-color-warning-fill-quiet);
    --wa-color-border-loud: var(--wa-color-warning-border-loud);
    --wa-color-border-normal: var(--wa-color-warning-border-normal);
    --wa-color-border-quiet: var(--wa-color-warning-border-quiet);
    --wa-color-on-loud: var(--wa-color-warning-on-loud);
    --wa-color-on-normal: var(--wa-color-warning-on-normal);
    --wa-color-on-quiet: var(--wa-color-warning-on-quiet);
  }

  .wa-danger,
  :host([variant='danger']) {
    --wa-color-fill-loud: var(--wa-color-danger-fill-loud);
    --wa-color-fill-normal: var(--wa-color-danger-fill-normal);
    --wa-color-fill-quiet: var(--wa-color-danger-fill-quiet);
    --wa-color-border-loud: var(--wa-color-danger-border-loud);
    --wa-color-border-normal: var(--wa-color-danger-border-normal);
    --wa-color-border-quiet: var(--wa-color-danger-border-quiet);
    --wa-color-on-loud: var(--wa-color-danger-on-loud);
    --wa-color-on-normal: var(--wa-color-danger-on-normal);
    --wa-color-on-quiet: var(--wa-color-danger-on-quiet);
  }
`;var Qo=z`
  @layer wa-component {
    /* Apply relative positioning only when needed to position wa-badge
     * This avoids creating a new stacking context for every button
     */

    /*
     * This rule needs to be before
     * :host {
         &:has(wa-badge) { position: relative; }
       }
     * Or else Safari breaks due to some unknown issue with Safari's CSS handling.
     * https://github.com/shoelace-style/webawesome/issues/3113
     */
    :host(:has(wa-badge)) {
      position: relative;
    }

    :host {
      display: inline-block;

      /* Workaround because Chrome doesn't like :host(:has()) below
       * https://issues.chromium.org/issues/40062355
       * Firefox doesn't like this nested rule, so both are needed */
      &:has(wa-badge) {
        position: relative;
      }
    }
  }

  .button {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    text-decoration: none;
    user-select: none;
    -webkit-user-select: none;
    white-space: nowrap;
    vertical-align: middle;
    transition-property: background, border, box-shadow, color, opacity, transform;
    transition-duration: var(--wa-transition-fast);
    transition-timing-function: var(--wa-transition-easing);
    transform-origin: center;
    cursor: pointer;
    padding: 0 var(--wa-form-control-padding-inline);
    font-family: inherit;
    font-size: inherit;
    font-weight: var(--wa-font-weight-action);
    height: var(--wa-form-control-height);
    width: 100%;

    background-color: var(--wa-color-fill-loud, var(--wa-color-neutral-fill-loud));

    border-color: transparent;
    color: var(--wa-color-on-loud, var(--wa-color-neutral-on-loud));
    border-start-start-radius: var(--_button-start-start-radius, var(--wa-form-control-border-radius));
    border-start-end-radius: var(--_button-start-end-radius, var(--wa-form-control-border-radius));
    border-end-start-radius: var(--_button-end-start-radius, var(--wa-form-control-border-radius));
    border-end-end-radius: var(--_button-end-end-radius, var(--wa-form-control-border-radius));
    border-style: var(--wa-form-control-border-style);
    border-width: var(--wa-form-control-border-width);
  }

  /* Hover and active transforms */
  .button:not(.disabled):not(.loading) {
    @media (hover: hover) {
      &:hover {
        transform: var(--wa-button-transform-hover);
      }
    }
    &:active {
      transform: var(--wa-button-transform-active);
    }

    @media (prefers-reduced-motion: reduce) {
      &:hover,
      &:active {
        transform: none;
      }
    }
  }

  /* Appearance modifiers */
  :host([appearance='plain']) {
    /* Indentation overrides for grouping */
    margin-inline-start: var(--_button-horizontal-indent);
    margin-block-start: var(--_button-vertical-indent);

    .button {
      color: var(--wa-color-on-quiet, var(--wa-color-neutral-on-quiet));
      background-color: transparent;
      border-color: transparent;
    }
    @media (hover: hover) {
      .button:not(.disabled):not(.loading):hover {
        color: var(--wa-color-on-quiet, var(--wa-color-neutral-on-quiet));
        background-color: var(--wa-color-fill-quiet, var(--wa-color-neutral-fill-quiet));
      }
    }
    .button:not(.disabled):not(.loading):active {
      color: var(--wa-color-on-quiet, var(--wa-color-neutral-on-quiet));
      background-color: color-mix(
        in oklab,
        var(--wa-color-fill-quiet, var(--wa-color-neutral-fill-quiet)),
        var(--wa-color-mix-active)
      );
    }
  }

  :host([appearance='outlined']) {
    /* Indentation overrides for grouping outlined */
    margin-inline-start: var(--_button-horizontal-indent-outlined);
    margin-block-start: var(--_button-vertical-indent-outlined);

    .button {
      color: var(--wa-color-on-quiet, var(--wa-color-neutral-on-quiet));
      background-color: transparent;
      border-color: var(--wa-color-border-loud, var(--wa-color-neutral-border-loud));
    }
    @media (hover: hover) {
      .button:not(.disabled):not(.loading):hover {
        color: var(--wa-color-on-quiet, var(--wa-color-neutral-on-quiet));
        background-color: var(--wa-color-fill-quiet, var(--wa-color-neutral-fill-quiet));
      }
    }
    .button:not(.disabled):not(.loading):active {
      color: var(--wa-color-on-quiet, var(--wa-color-neutral-on-quiet));
      background-color: color-mix(
        in oklab,
        var(--wa-color-fill-quiet, var(--wa-color-neutral-fill-quiet)),
        var(--wa-color-mix-active)
      );
    }
  }

  :host([appearance='filled']) {
    /* Indentation overrides for grouping */
    margin-inline-start: var(--_button-horizontal-indent);
    margin-block-start: var(--_button-vertical-indent);

    .button {
      color: var(--wa-color-on-normal, var(--wa-color-neutral-on-normal));
      background-color: var(--wa-color-fill-normal, var(--wa-color-neutral-fill-normal));
      border-color: transparent;
    }
    @media (hover: hover) {
      .button:not(.disabled):not(.loading):hover {
        color: var(--wa-color-on-normal, var(--wa-color-neutral-on-normal));
        background-color: color-mix(
          in oklab,
          var(--wa-color-fill-normal, var(--wa-color-neutral-fill-normal)),
          var(--wa-color-mix-hover)
        );
      }
    }
    .button:not(.disabled):not(.loading):active {
      color: var(--wa-color-on-normal, var(--wa-color-neutral-on-normal));
      background-color: color-mix(
        in oklab,
        var(--wa-color-fill-normal, var(--wa-color-neutral-fill-normal)),
        var(--wa-color-mix-active)
      );
    }
  }

  :host([appearance='filled-outlined']) {
    /* Indentation overrides for grouping outlined */
    margin-inline-start: var(--_button-horizontal-indent-outlined);
    margin-block-start: var(--_button-vertical-indent-outlined);

    .button {
      color: var(--wa-color-on-normal, var(--wa-color-neutral-on-normal));
      background-color: var(--wa-color-fill-normal, var(--wa-color-neutral-fill-normal));
      border-color: var(--wa-color-border-normal, var(--wa-color-neutral-border-normal));
    }
    @media (hover: hover) {
      .button:not(.disabled):not(.loading):hover {
        color: var(--wa-color-on-normal, var(--wa-color-neutral-on-normal));
        background-color: color-mix(
          in oklab,
          var(--wa-color-fill-normal, var(--wa-color-neutral-fill-normal)),
          var(--wa-color-mix-hover)
        );
      }
    }
    .button:not(.disabled):not(.loading):active {
      color: var(--wa-color-on-normal, var(--wa-color-neutral-on-normal));
      background-color: color-mix(
        in oklab,
        var(--wa-color-fill-normal, var(--wa-color-neutral-fill-normal)),
        var(--wa-color-mix-active)
      );
    }
  }

  :host([appearance='accent']) {
    /* Indentation overrides for grouping */
    margin-inline-start: var(--_button-horizontal-indent);
    margin-block-start: var(--_button-vertical-indent);

    .button {
      color: var(--wa-color-on-loud, var(--wa-color-neutral-on-loud));
      background-color: var(--wa-color-fill-loud, var(--wa-color-neutral-fill-loud));
      border-color: transparent;
    }
    @media (hover: hover) {
      .button:not(.disabled):not(.loading):hover {
        background-color: color-mix(
          in oklab,
          var(--wa-color-fill-loud, var(--wa-color-neutral-fill-loud)),
          var(--wa-color-mix-hover)
        );
      }
    }
    .button:not(.disabled):not(.loading):active {
      background-color: color-mix(
        in oklab,
        var(--wa-color-fill-loud, var(--wa-color-neutral-fill-loud)),
        var(--wa-color-mix-active)
      );
    }
  }

  /* Focus states */
  .button:focus {
    outline: none;
  }

  .button:focus-visible {
    outline: var(--wa-focus-ring);
    outline-offset: var(--wa-focus-ring-offset);
  }

  /* Disabled state */
  :host([disabled]) {
    opacity: 0.5;
    cursor: not-allowed;

    /* When disabled, prevent mouse events from bubbling up from children */
    .button {
      pointer-events: none;
    }
  }

  /* Keep it last so Safari doesn't stop parsing this block */
  .button::-moz-focus-inner {
    border: 0;
  }

  /* Icon buttons */
  .button.is-icon-button {
    outline-offset: 2px;
    width: var(--wa-form-control-height);
    aspect-ratio: 1;
  }

  /* Icon buttons with a caret need to grow to fit both the icon and the caret */
  .button.is-icon-button.caret {
    width: auto;
    aspect-ratio: auto;
    min-width: var(--wa-form-control-height);
  }

  /* Pill modifier */
  :host([pill]) .button {
    border-start-start-radius: var(--_button-start-start-radius, var(--wa-border-radius-pill));
    border-start-end-radius: var(--_button-start-end-radius, var(--wa-border-radius-pill));
    border-end-start-radius: var(--_button-end-start-radius, var(--wa-border-radius-pill));
    border-end-end-radius: var(--_button-end-end-radius, var(--wa-border-radius-pill));
  }

  /*
   * Label
   */

  .start,
  .end {
    flex: 0 0 auto;
    display: flex;
    align-items: center;
    pointer-events: none;
  }

  .label {
    display: inline-block;
  }

  .is-icon-button .label {
    display: flex;
    justify-content: center;
  }

  .label::slotted(wa-icon) {
    align-self: center;
  }

  /*
   * Caret modifier
   */

  wa-icon[part='caret'] {
    display: flex;
    align-self: center;
    align-items: center;

    &::part(svg) {
      width: 0.875em;
      height: 0.875em;
    }

    .button:has(&) .end {
      display: none;
    }
  }

  /*
   * Loading modifier
   */

  .loading {
    position: relative;
    cursor: wait;

    .start,
    .label,
    .end,
    .caret {
      /* Hidden with opacity, not visibility, so the label stays in the accessibility tree */
      opacity: 0;

      /* Unlike visibility: hidden, opacity leaves the content clickable */
      pointer-events: none;
    }

    wa-spinner {
      --indicator-color: currentColor;
      --track-color: color-mix(in oklab, currentColor, transparent 90%);

      position: absolute;
      font-size: 1em;
      height: 1em;
      width: 1em;
      top: calc(50% - 0.5em);
      left: calc(50% - 0.5em);
    }
  }

  /*
   * Badges
   */

  .button ::slotted(wa-badge) {
    border-color: var(--wa-color-surface-default);
    position: absolute;
    inset-block-start: 0;
    inset-inline-end: 0;
    translate: 50% -50%;
    pointer-events: none;
  }

  :host(:dir(rtl)) ::slotted(wa-badge) {
    translate: -50% -50%;
  }

  /*
  * Button spacing
  */

  slot[name='start']::slotted(*) {
    margin-inline-end: 0.75em;
  }

  slot[name='end']::slotted(*),
  .button:not(.visually-hidden-label) [part='caret'] {
    margin-inline-start: 0.75em;
  }
`;var Jo=Symbol.for(""),Gn=t=>{if(t?.r===Jo)return t?._$litStatic$};var fi=(t,...e)=>({_$litStatic$:e.reduce((i,o,n)=>i+(r=>{if(r._$litStatic$!==void 0)return r._$litStatic$;throw Error(`Value passed to 'literal' function must be a 'literal' result: ${r}. Use 'unsafeStatic' to pass non-literal values, but
            take care to ensure page security.`)})(o)+t[n+1],t[0]),r:Jo}),Zo=new Map,gi=t=>(e,...i)=>{let o=i.length,n,r,a=[],s=[],l,u=0,c=!1;for(;u<o;){for(l=e[u];u<o&&(r=i[u],(n=Gn(r))!==void 0);)l+=n+e[++u],c=!0;u!==o&&s.push(r),a.push(l),u++}if(u===o&&a.push(e[o]),c){let m=a.join("$$lit$$");(e=Zo.get(m))===void 0&&(a.raw=a,Zo.set(m,e=a)),i=s}return t(e,...i)},qe=gi(_),$d=gi(Ii),kd=gi(Mi);var v=class extends tt{constructor(){super(...arguments),this.assumeInteractionOn=["click"],this.hasSlotController=new Mt(this,"[default]","start","end"),this.localize=new Q(this),this.invalid=!1,this.isIconButton=!1,this.title="",this.variant="neutral",this.appearance="accent",this.size="m",this.withCaret=!1,this.withStart=!1,this.withEnd=!1,this.disabled=!1,this.loading=!1,this.pill=!1,this.type="button"}static get validators(){return[...super.validators,Ko()]}handleSizeChange(){Lt(this.localName,this.size)}constructLightDOMButton(){let t=document.createElement("button");for(let e of this.attributes)e.name!=="style"&&t.setAttribute(e.name,e.value);return t.type=this.type,t.style.position="absolute !important",t.style.width="0 !important",t.style.height="0 !important",t.style.clipPath="inset(50%) !important",t.style.overflow="hidden !important",t.style.whiteSpace="nowrap !important",this.name&&(t.name=this.name),t.value=this.value||"",t}handleClick(t){if(this.disabled||this.loading){t.preventDefault(),t.stopImmediatePropagation();return}if(this.type!=="submit"&&this.type!=="reset"||!this.getForm())return;let i=!1,o=()=>{if(i||(i=!0,window.removeEventListener("click",n),t.defaultPrevented))return;let r=this.constructLightDOMButton();this.parentElement?.append(r),r.click(),r.remove()},n=r=>{r===t&&o()};window.addEventListener("click",n),setTimeout(o)}handleInvalid(){this.dispatchEvent(new He)}handleLabelSlotChange(){let t=this.labelSlot.assignedNodes({flatten:!0}),e=!1,i=!1,o=!1,n=!1;[...t].forEach(r=>{if(r.nodeType===Node.ELEMENT_NODE){let a=r;a.localName==="wa-icon"?(i=!0,e||(e=a.label!==void 0)):n=!0}else r.nodeType===Node.TEXT_NODE&&(r.textContent?.trim()||"").length>0&&(o=!0)}),this.isIconButton=i&&!o&&!n,this.customStates.set("icon-button",this.isIconButton),this.isIconButton&&!e&&console.warn('Icon buttons must have a label for screen readers. Add <wa-icon label="..."> to remove this warning.',this)}isButton(){return!this.href}isLink(){return!!this.href}handleDisabledChange(){this.customStates.set("disabled",this.disabled),this.updateValidity()}handleHrefChange(){this.customStates.set("link",this.isLink())}handleLoadingChange(){this.customStates.set("loading",this.loading)}setValue(...t){}click(){this.button.click()}focus(t){this.button.focus(t)}blur(){this.button.blur()}render(){let t=this.isLink(),e=t?fi`a`:fi`button`;return qe`
      <${e}
        part="base button"
        class=${Pt({button:!0,caret:this.withCaret,disabled:this.disabled,loading:this.loading,rtl:this.localize.dir()==="rtl","has-label":this.hasSlotController.test("[default]"),"has-start":this.hasSlotController.test("start","withStart"),"has-end":this.hasSlotController.test("end","withEnd"),"is-icon-button":this.isIconButton})}
        ?disabled=${T(t?void 0:this.disabled)}
        type=${T(t?void 0:this.type)}
        title=${this.title}
        name=${T(t?void 0:this.name)}
        value=${T(t?void 0:this.value)}
        href=${T(t?this.href:void 0)}
        target=${T(t?this.target:void 0)}
        download=${T(t?this.download:void 0)}
        rel=${T(t&&this.rel?this.rel:void 0)}
        role=${T(t?void 0:"button")}
        aria-disabled=${T(t&&this.disabled?"true":void 0)}
        aria-busy=${this.loading?"true":"false"}
        tabindex=${this.disabled?"-1":"0"}
        @invalid=${this.isButton()?this.handleInvalid:null}
        @click=${this.handleClick}
      >
        <slot name="start" part="start" class="start"></slot>
        <slot part="label" class="label" @slotchange=${this.handleLabelSlotChange}></slot>
        <slot name="end" part="end" class="end"></slot>
        ${this.withCaret?qe`
                <wa-icon part="caret" class="caret" library="system" name="chevron-down" variant="solid"></wa-icon>
              `:""}
        ${this.loading?qe`<wa-spinner part="spinner"></wa-spinner>`:""}
      </${e}>
    `}};v.shadowRootOptions={...tt.shadowRootOptions,delegatesFocus:!0};v.css=[Qo,Go,xe];d([N(".button")],v.prototype,"button",2);d([N("slot:not([name])")],v.prototype,"labelSlot",2);d([xt()],v.prototype,"invalid",2);d([xt()],v.prototype,"isIconButton",2);d([h()],v.prototype,"title",2);d([h({reflect:!0})],v.prototype,"variant",2);d([h({reflect:!0})],v.prototype,"appearance",2);d([h({reflect:!0})],v.prototype,"size",2);d([U("size")],v.prototype,"handleSizeChange",1);d([h({attribute:"with-caret",type:Boolean,reflect:!0})],v.prototype,"withCaret",2);d([h({attribute:"with-start",type:Boolean})],v.prototype,"withStart",2);d([h({attribute:"with-end",type:Boolean})],v.prototype,"withEnd",2);d([h({type:Boolean})],v.prototype,"disabled",2);d([h({type:Boolean,reflect:!0})],v.prototype,"loading",2);d([h({type:Boolean,reflect:!0})],v.prototype,"pill",2);d([h()],v.prototype,"type",2);d([h({reflect:!0})],v.prototype,"name",2);d([h({reflect:!0})],v.prototype,"value",2);d([h({reflect:!0})],v.prototype,"href",2);d([h()],v.prototype,"target",2);d([h()],v.prototype,"rel",2);d([h()],v.prototype,"download",2);d([h({attribute:"formaction"})],v.prototype,"formAction",2);d([h({attribute:"formenctype"})],v.prototype,"formEnctype",2);d([h({attribute:"formmethod"})],v.prototype,"formMethod",2);d([h({attribute:"formnovalidate",type:Boolean})],v.prototype,"formNoValidate",2);d([h({attribute:"formtarget"})],v.prototype,"formTarget",2);d([U("disabled",{waitUntilFirstUpdate:!0})],v.prototype,"handleDisabledChange",1);d([U("href")],v.prototype,"handleHrefChange",1);d([U("loading",{waitUntilFirstUpdate:!0})],v.prototype,"handleLoadingChange",1);v=d([H("wa-button")],v);v.disableWarning?.("change-in-update");var tn=z`
  :host {
    --track-width: 2px;
    --track-color: var(--wa-color-neutral-fill-normal);
    --indicator-color: var(--wa-color-brand-fill-loud);
    --speed: 2s;
    --size: 1em;

    /*
      Resizing a spinner element using anything but font-size will break the animation because the animation uses em
      units. Therefore, if a spinner is used in a flex container without \`flex: none\` applied, the spinner can
      grow/shrink and break the animation. The use of \`flex: none\` on the host element prevents this by always having
      the spinner sized according to its actual dimensions.
    */
    flex: none;
    display: inline-flex;
    width: var(--size);
    height: var(--size);
  }

  svg {
    width: 100%;
    height: 100%;
    aspect-ratio: 1;
    animation: spin var(--speed) linear infinite;
  }

  .track,
  .indicator {
    --radius: calc(var(--size) / 2 - var(--track-width) / 2);
    --circumference: calc(var(--radius) * 2 * 3.141592654);

    cx: calc(var(--size) / 2);
    cy: calc(var(--size) / 2);
    r: var(--radius);
    fill: none;
    stroke-width: var(--track-width);
  }

  .track {
    stroke: var(--track-color);
  }

  .indicator {
    stroke: var(--indicator-color);
    stroke-linecap: round;
    stroke-dasharray: calc(0.597 * var(--circumference)), calc(0.796 * var(--circumference));
    stroke-dashoffset: calc(-0.04 * var(--circumference));
    animation: dash 1.5s ease-in-out infinite;
  }

  @keyframes spin {
    0% {
      transform: rotate(0deg);
    }
    100% {
      transform: rotate(360deg);
    }
  }

  @keyframes dash {
    0% {
      stroke-dasharray: calc(0.008 * var(--circumference)), calc(1.194 * var(--circumference));
      stroke-dashoffset: 0;
    }
    50% {
      stroke-dasharray: calc(0.716 * var(--circumference)), calc(1.194 * var(--circumference));
      stroke-dashoffset: calc(-0.278 * var(--circumference));
    }
    100% {
      stroke-dasharray: calc(0.716 * var(--circumference)), calc(1.194 * var(--circumference));
      stroke-dashoffset: calc(-0.987 * var(--circumference));
    }
  }
`;var bi=class extends I{constructor(){super(...arguments),this.localize=new Q(this)}render(){return _`
      <svg
        part="base spinner"
        role="progressbar"
        aria-label=${this.localize.term("loading")}
        fill="none"
        xmlns="http://www.w3.org/2000/svg"
      >
        <circle class="track" />
        <circle class="indicator" />
      </svg>
    `}};bi.css=tn;bi=d([H("wa-spinner")],bi);})();
/*! Bundled license information:

@awesome.me/webawesome/dist/chunks/chunk.2LXKNNNE.js:
@awesome.me/webawesome/dist/chunks/chunk.4LIBWWJL.js:
@awesome.me/webawesome/dist/chunks/chunk.XACHVULF.js:
@awesome.me/webawesome/dist/chunks/chunk.4ZAKP7NY.js:
@awesome.me/webawesome/dist/chunks/chunk.MS7V3TZI.js:
@awesome.me/webawesome/dist/chunks/chunk.3NKIHICW.js:
@awesome.me/webawesome/dist/chunks/chunk.PX3HMKF7.js:
@awesome.me/webawesome/dist/chunks/chunk.3H2FQERJ.js:
@awesome.me/webawesome/dist/chunks/chunk.KNJT7KBU.js:
@awesome.me/webawesome/dist/chunks/chunk.RPQJAXXR.js:
@awesome.me/webawesome/dist/chunks/chunk.G5ZZIGWB.js:
@awesome.me/webawesome/dist/chunks/chunk.JATN5J6W.js:
@awesome.me/webawesome/dist/chunks/chunk.PZAN6FPN.js:
@awesome.me/webawesome/dist/chunks/chunk.6A2QCYWV.js:
@awesome.me/webawesome/dist/chunks/chunk.I44XFDAB.js:
@awesome.me/webawesome/dist/chunks/chunk.7VGCIHDG.js:
@awesome.me/webawesome/dist/chunks/chunk.AOKMSJXD.js:
@awesome.me/webawesome/dist/chunks/chunk.DXTFJTZJ.js:
@awesome.me/webawesome/dist/chunks/chunk.GHVTQNR4.js:
@awesome.me/webawesome/dist/chunks/chunk.RWNXKUCF.js:
@awesome.me/webawesome/dist/chunks/chunk.O2UJEIYG.js:
@awesome.me/webawesome/dist/chunks/chunk.ZWQCGLB5.js:
@awesome.me/webawesome/dist/chunks/chunk.HS5AYC6E.js:
@awesome.me/webawesome/dist/chunks/chunk.VPYLFBIX.js:
@awesome.me/webawesome/dist/chunks/chunk.Q3VTLUCL.js:
@awesome.me/webawesome/dist/chunks/chunk.PM4OOGCP.js:
@awesome.me/webawesome/dist/chunks/chunk.GQC6SCH2.js:
@awesome.me/webawesome/dist/chunks/chunk.YDQCS2HK.js:
@awesome.me/webawesome/dist/chunks/chunk.WDIIGUNP.js:
@awesome.me/webawesome/dist/chunks/chunk.GLCHG5AS.js:
@awesome.me/webawesome/dist/chunks/chunk.NRKYOGEO.js:
@awesome.me/webawesome/dist/chunks/chunk.NX2QTWKA.js:
@awesome.me/webawesome/dist/components/dropdown/dropdown.js:
@awesome.me/webawesome/dist/components/dropdown-item/dropdown-item.js:
@awesome.me/webawesome/dist/chunks/chunk.HKHINDC2.js:
@awesome.me/webawesome/dist/chunks/chunk.GJHWGHPP.js:
@awesome.me/webawesome/dist/chunks/chunk.RMZ7BVDM.js:
@awesome.me/webawesome/dist/chunks/chunk.SP42P4TE.js:
@awesome.me/webawesome/dist/chunks/chunk.VLFDM2FM.js:
@awesome.me/webawesome/dist/chunks/chunk.R7QX4M6R.js:
@awesome.me/webawesome/dist/chunks/chunk.VC3BPUZJ.js:
@awesome.me/webawesome/dist/chunks/chunk.QZIJJDLY.js:
@awesome.me/webawesome/dist/chunks/chunk.XNTP7DEQ.js:
@awesome.me/webawesome/dist/chunks/chunk.FXSW5TAK.js:
@awesome.me/webawesome/dist/chunks/chunk.UTUZX7MH.js:
@awesome.me/webawesome/dist/chunks/chunk.W7A2VLCT.js:
@awesome.me/webawesome/dist/chunks/chunk.F5GCMWEA.js:
@awesome.me/webawesome/dist/components/dialog/dialog.js:
  (*! Copyright 2026 Fonticons, Inc. - https://webawesome.com/license *)

@lit/reactive-element/css-tag.js:
  (**
   * @license
   * Copyright 2019 Google LLC
   * SPDX-License-Identifier: BSD-3-Clause
   *)

@lit/reactive-element/reactive-element.js:
lit-html/lit-html.js:
lit-element/lit-element.js:
@lit/reactive-element/decorators/custom-element.js:
@lit/reactive-element/decorators/property.js:
@lit/reactive-element/decorators/state.js:
@lit/reactive-element/decorators/event-options.js:
@lit/reactive-element/decorators/base.js:
@lit/reactive-element/decorators/query.js:
@lit/reactive-element/decorators/query-all.js:
@lit/reactive-element/decorators/query-async.js:
@lit/reactive-element/decorators/query-assigned-nodes.js:
lit-html/directive.js:
  (**
   * @license
   * Copyright 2017 Google LLC
   * SPDX-License-Identifier: BSD-3-Clause
   *)

lit-html/is-server.js:
  (**
   * @license
   * Copyright 2022 Google LLC
   * SPDX-License-Identifier: BSD-3-Clause
   *)

@lit/reactive-element/decorators/query-assigned-elements.js:
  (**
   * @license
   * Copyright 2021 Google LLC
   * SPDX-License-Identifier: BSD-3-Clause
   *)

lit-html/directives/if-defined.js:
lit-html/directives/class-map.js:
  (**
   * @license
   * Copyright 2018 Google LLC
   * SPDX-License-Identifier: BSD-3-Clause
   *)

lit-html/directive-helpers.js:
lit-html/static.js:
  (**
   * @license
   * Copyright 2020 Google LLC
   * SPDX-License-Identifier: BSD-3-Clause
   *)
*/
