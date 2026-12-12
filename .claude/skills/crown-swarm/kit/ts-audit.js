const fs=require("fs");
const [,, minePath, devPath, curPath, write]=process.argv;
const esc=s=>s;
function each(t, fn){ // iterate contexts and messages, message-by-message
  return t.replace(/<context>([\s\S]*?)<\/context>/g,(cblock,inner)=>{
    const ctx=/<name>([^<]*)<\/name>/.exec(inner)[1];
    return cblock.replace(/<message(?: [^>]*)?>[\s\S]*?<\/message>/g,(msg)=>{
      const src=/<source>([\s\S]*?)<\/source>/.exec(msg)[1];
      const tr=/<translation[^>]*\/>|<translation[^>]*>[\s\S]*?<\/translation>/.exec(msg)[0];
      const out=fn(ctx,src,tr,msg);return out===undefined?msg:msg.replace(tr,out);});});
}
const map=t=>{const m=new Map();each(t,(c,s,tr)=>{m.set(c+"\0"+s,tr);});return m;};
const mine=map(fs.readFileSync(minePath,"utf8")), dev=map(fs.readFileSync(devPath,"utf8"));
let cur=fs.readFileSync(curPath,"utf8");let fixed=[],bad=[],newCount=0;
cur=each(cur,(c,s,tr)=>{const k=c+"\0"+s;
  const want=dev.has(k)?dev.get(k):mine.get(k);
  if(!dev.has(k))newCount++;
  if(want===undefined){bad.push("NO SOURCE: "+c+" :: "+s);return;}
  if(/type="unfinished"/.test(want)) bad.push("UNFINISHED: "+c+" :: "+s);
  if(tr.replace(/\r/g,"")!==want.replace(/\r/g,"")){fixed.push(c+" :: "+s+"\n   was: "+tr+"\n   now: "+want);return want;}
});
console.log("new strings:",newCount);console.log("mismatches:",fixed.length);console.log(fixed.join("\n"));console.log(bad.join("\n"));
if(write==="write")fs.writeFileSync(curPath,cur);
