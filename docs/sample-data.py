"""Writes an invented home folder, for the pictures in the README.

    python3 docs/sample-data.py /tmp/sample-home
    HOME=/tmp/sample-home ./observatory --addr 127.0.0.1:47834 --notify=false

Take the pictures within a minute or two at 1440x900: Overview, Projects, the
storefront project, Connections, Timeline, Messages, a conversation and Risky actions. Three small programs stand in for open sessions and stop by themselves.
"""
import json,os,random,sys,time,datetime,uuid,subprocess
if len(sys.argv)!=2 or os.path.exists(sys.argv[1]): sys.exit("usage: sample-data.py NEW_FOLDER")
R=random.Random(7);H=os.path.abspath(sys.argv[1])
now=time.time();U=datetime.timezone.utc
iso=lambda t:datetime.datetime.fromtimestamp(t,U).strftime('%Y-%m-%dT%H:%M:%S.%f')[:-3]+'Z'
uid=lambda:str(uuid.UUID(int=R.getrandbits(128),version=4))
def wr(p,rows):
    os.makedirs(os.path.dirname(p),exist_ok=True)
    with open(p,'w') as f:
        for r in rows:f.write(json.dumps(r)+'\n')
code=H+'/code/'
# Small repositories, so the sessions have real folders and packages to work in.
SRC={'storefront':['apps/web/src/checkout/Payment.tsx','apps/web/src/checkout/CardField.tsx','apps/web/src/search/Results.tsx','apps/admin/src/Orders.tsx','packages/ui/src/Button.tsx','packages/ui/src/Field.tsx','packages/cart/src/total.ts','packages/config/index.js'],
'billing-api':['tax/rules.go','tax/rules_test.go','invoice/pdf.go','queue/receipts.go'],'mobile-app':['src/screens/Reports.tsx','src/offline/store.ts'],'docs-site':['pages/api.md','pages/start.md']}
for repo,files in SRC.items():
    tops={'/'.join(f.split('/')[:2]) for f in files if f.startswith(('apps/','packages/'))}
    for f in files+[t+'/package.json' for t in tops]:
        os.makedirs(os.path.dirname(code+repo+'/'+f),exist_ok=True);open(code+repo+'/'+f,'w').write('{}\n')
    subprocess.run(['git','init','-q',code+repo],check=True);subprocess.run(['git','-C',code+repo,'add','.'],check=True)
def claude(title,project,start,mins,out,model='claude-opus-5-6',subs=(),end='done',cost=None,peer=None,fork=None,err=False,ask=False,branch='main',prs=(),tool='Bash',cmd='npm test',what='Run the tests',talk=(),steps=(),queued=0,app=None,files=None):
    id=uid();rows=[{'type':'ai-title','aiTitle':title}];cwd=code+project
    files=files or [project+'/'+f for f in R.sample(SRC[project],2)]
    def U_(t,c,**k): rows.append({'type':'user','timestamp':iso(t),'cwd':cwd,'gitBranch':branch,'entrypoint':'cli','message':{'role':'user','content':c},**k})
    n=max(3,int(mins/2.5));m=[0]
    def A(t,c,stop,o): m[0]+=1;rows.append({'type':'assistant','timestamp':iso(t),'message':{'role':'assistant','id':f'm{m[0]}','model':model,'stop_reason':stop,'content':c,'usage':{'input_tokens':900,'output_tokens':int(o),'cache_read_input_tokens':int(o*22),'cache_creation_input_tokens':int(o*2)}}})
    U_(start,talk[0] if talk else title)
    if app:
        name,ch,th=app
        rows.append({'type':'attachment','timestamp':iso(start),'attachment':{'type':'prompt_snapshot','systemPrompt':[f'Project: "{name}" (id: `{ch}`)\n(https://claude.ai/code/project/{ch}?thread={th})']}})
    for i,f in enumerate(files):
        A(start+5+i,[{'type':'tool_use','id':f'e{i}','name':'Edit','input':{'file_path':code+f}}],'tool_use',40)
        U_(start+6+i,[{'type':'tool_result','tool_use_id':f'e{i}','content':'ok'}])
    if peer: U_(start+30,'Update from the other session',isMeta=True,origin={'kind':'peer','from':'x','name':peer})
    for i in range(n):
        t=start+20+i*mins*60/n;last=i==n-1
        c=cmd;w=what;out_='ok'
        if steps and not last: w,c,out_=steps[i%len(steps)]
        if i and i%4==0 and i//4<len(talk):
            kind,text=talk[i//4]
            if kind=='you': U_(t-8,text)
            else: A(t-8,[{'type':'text','text':text}],'tool_use',60)
        if last and end=='running': A(now-14,[{'type':'tool_use','id':f't{i}','name':tool,'input':{'command':cmd,'description':what}}],'tool_use',out/n);break
        if i<len(prs): c='gh pr create --fill'
        A(t,[{'type':'tool_use','id':f't{i}','name':tool,'input':{'command':c,'description':w}}],'tool_use',out/n*R.uniform(.5,1.5))
        U_(t+mins*60/n*.6,[{'type':'tool_result','tool_use_id':f't{i}','content':prs[i] if i<len(prs) else out_}])
    rows+=[{'type':'queue-operation','operation':'enqueue','timestamp':iso(now-60)}]*queued
    if cost is None: cost=out*0.000085
    rows.append({'type':'cost-state','totalCostUSD':round(cost,2)})
    e=start+mins*60
    if ask: A(e,[{'type':'tool_use','id':'q','name':'AskUserQuestion','input':{}}],'tool_use',90)
    elif err: rows.append({'type':'assistant','timestamp':iso(e),'isApiErrorMessage':True,'error':'rate_limit','message':{'role':'assistant','content':[]}})
    elif end=='done': A(e,[{'type':'text','text':'Done. All tests pass.'}],'end_turn',120)
    d=f'{H}/.claude/projects/{project}/{id}'
    if fork: rows.insert(0,{'type':'user','timestamp':iso(start-1),'forkedFrom':{'sessionId':fork},'cwd':cwd,'message':{'role':'user','content':title}})
    wr(d+'.jsonl',rows)
    if end=='done' or err: os.utime(d+'.jsonl',(e,e))
    for k,(task,kind,at,length,o,fin) in enumerate(subs):
        a='agent-'+uid()[:13].replace('-','');p=f'{d}/subagents/{a}'
        t=start+at*60;rr=[{'type':'user','timestamp':iso(t),'isSidechain':True,'sessionId':id,'cwd':cwd,'message':{'role':'user','content':task}}]
        q=max(3,length//2)
        for i in range(q):
            x=t+10+i*length*60/q
            rr.append({'type':'assistant','timestamp':iso(min(x,now-5)),'isSidechain':True,'sessionId':id,'message':{'role':'assistant','id':f's{i}','model':'claude-sonnet-5-6','stop_reason':'tool_use','content':[{'type':'tool_use','id':f'u{i}','name':'Grep','input':{'pattern':'x'}}],'usage':{'input_tokens':500,'output_tokens':int(o/q),'cache_read_input_tokens':o}}})
            if i<q-1 or fin: rr.append({'type':'user','timestamp':iso(min(x+length*30/q,now-4)),'isSidechain':True,'sessionId':id,'cwd':cwd,'message':{'role':'user','content':[{'type':'tool_result','tool_use_id':f'u{i}','content':'ok'}]}})
        wr(p+'.jsonl',rr);json.dump({'description':task,'agentType':kind,'finished':fin},open(p+'.meta.json','w'))
        if fin: os.utime(p+'.jsonl',(t+length*60,)*2)
    return id
def cc(title,project,start,mins,out,cost):
    id=uid();rows=[{'type':'session','timestamp':iso(start),'cwd':code+project},{'type':'session_info','name':title},{'type':'message','timestamp':iso(start),'message':{'role':'user','content':[{'type':'text','text':title}]}}]
    n=max(3,int(mins/3))
    for i in range(n):
        t=start+20+i*mins*60/n;l=i==n-1
        rows.append({'type':'message','timestamp':iso(t),'model':'qwen-3-coder','usage':{'inputTokens':int(out*20/n),'outputTokens':int(out/n),'cacheReadTokens':int(out*15/n),'costUsd':cost/n},'message':{'role':'assistant','content':[{'type':'text','text':'Finished.'}] if l else [{'type':'tool_use','id':f't{i}','name':'shell_command','input':{'command':'npm run build'}}]}})
        if not l: rows.append({'type':'message','timestamp':iso(t+60),'message':{'role':'user','content':[{'type':'tool_result','tool_use_id':f't{i}','content':'ok'}]}})
    p=f'{H}/.commandcode/projects/users-sam/{id}.jsonl';wr(p,rows);os.utime(p,(start+mins*60,)*2)
def codex(title,project,start,mins,out,used=None):
    id=uid();rows=[{'type':'session_meta','timestamp':iso(start),'payload':{'id':id,'cwd':code+project,'originator':'codex_cli'}},{'type':'turn_context','timestamp':iso(start),'payload':{'model':'gpt-5-codex'}},{'type':'event_msg','timestamp':iso(start),'payload':{'type':'task_started'}},{'type':'response_item','timestamp':iso(start),'payload':{'type':'message','role':'user','content':[{'type':'input_text','text':title}]}}]
    n=max(3,int(mins/3))
    for i in range(1,n+1):
        p={'type':'token_count','info':{'total_token_usage':{'input_tokens':out*18*i//n,'output_tokens':out*i//n,'cached_input_tokens':out*14*i//n}}}
        if used: p['rate_limits']={'plan_type':'plus','primary':{'used_percent':used,'window_minutes':10080,'resets_at':int(now+3.2*86400)}}
        rows.append({'type':'event_msg','timestamp':iso(start+mins*60*i/n),'payload':p})
        rows.append({'type':'response_item','timestamp':iso(start+mins*60*i/n),'payload':{'type':'function_call','name':'exec','call_id':str(i)}})
    rows.append({'type':'event_msg','timestamp':iso(start+mins*60+5),'payload':{'type':'task_complete'}})
    p=f'{H}/.codex/sessions/2026/{id}.jsonl';wr(p,rows);os.utime(p,(start+mins*60,)*2)
T=['Fix the flaky checkout test','Add dark mode to settings','Speed up the product search','Move emails to a queue','Write the release notes','Add CSV export to reports','Upgrade to the new router','Clean up unused styles','Handle expired coupons','Cache the price lookup','Add retry to webhook delivery','Paginate the orders list','Validate addresses at checkout','Remove the old login page','Document the public API','Fix time zones in invoices','Add rate limits to sign-up','Split the billing module','Test the refund flow','Improve image loading']
P=['storefront','billing-api','mobile-app','docs-site'];mid=datetime.datetime.now().replace(hour=0,minute=0,second=0,microsecond=0)
hr=datetime.datetime.now().hour
k=0
for back in range(13,-1,-1):
    day=mid-datetime.timedelta(days=back)
    for _ in range(R.choice([1,2]) if day.weekday()>4 else R.choice([3,4,5])):
        h=R.choice([9,10,10,11,11,14,14,15,15,16,17,20]);m=R.randint(12,70);s=(day+datetime.timedelta(hours=h,minutes=R.randint(0,50))).timestamp()
        if s+m*60>now-7200: continue
        t=T[k%len(T)];p=P[k%4] if R.random()<.8 else 'storefront';k+=1;o=int(m*R.uniform(700,2600));w=R.random()
        pr=[f'https://github.com/example/{p}/pull/{100+k}'] if R.random()<.5 else []
        if w<.62: claude(t,p,s,m,o,R.choice(['claude-opus-5-6','claude-opus-5-6','claude-sonnet-5-6']),prs=pr,subs=[('Find every caller','Explore',3,6,5200,True)] if R.random()<.25 else ())
        elif w<.82: cc(t,p,s,m,o,o*0.00002)
        else: codex(t,p,s,m,o,None)
# today: one team of connected agents, and others at work
A=claude('Plan the checkout redesign','storefront',now-150*60,55,96000,prs=['https://github.com/example/storefront/pull/214','https://github.com/example/storefront/pull/215'],subs=[('Map the current checkout steps','Explore',4,14,21000,True),('Compare three payment forms','general-purpose',6,22,34000,True),('Review the accessibility of each step','general-purpose',20,18,26000,True),('Check how taxes are rounded','Explore',30,12,11000,True)])
B=claude('Build the new payment form','storefront',now-62*60,61.6,142000,end='running',peer='Plan the checkout redesign',branch='feat/payment-form',cmd='npm test -- payment-form',what='Run the payment form tests',queued=1,
    talk=['Build the new payment form from the plan. Keep the old one until the tests pass.',('agent','The plan is clear. I will start with the card fields, then errors, then small screens.'),('you','Show the error next to the field, not at the top.'),('agent','Agreed. Each error now sits **under its own field**, and screen readers read it out.\n\n| Field | Error shown |\n|---|---|\n| Card number | `This card number is too short` |\n| Expiry | `This card has expired` |\n\nWhat changed:\n\n1. `CardField.tsx` takes an `error` and links it to the input\n2. The banner at the top is gone'),('you','Good. Check it on a small phone too.'),('agent','I gave the small screen check to a subagent and will keep going with the tests.')],
    steps=[('Read the plan','cat docs/checkout-plan.md','1. Card fields\n2. Errors\n3. Small screens'),('Find the old form','rg -l OldPaymentForm src','src/checkout/Payment.tsx\nsrc/checkout/index.ts'),('Check the types','npx tsc --noEmit','No errors'),('Run the payment form tests','npm test -- payment-form','18 passed, 0 failed')],subs=[('Write tests for card errors','general-purpose',12,20,31000,True),('Check the form on small screens','general-purpose',48,13,18000,False)])
C=claude('Move the billing API to the new tax rules','billing-api',now-48*60,47.6,88000,end='running',peer='Plan the checkout redesign',branch='feat/tax-rules',files=['billing-api/tax/rules.go','billing-api/tax/rules_test.go','storefront/packages/cart/src/total.ts'],cmd='go test ./...',what='Test every tax rule',steps=[('Test the tax rules','go test ./tax','ok'),('Start over from main','git reset --hard origin/main','HEAD is now at 4be1d2c'),('Remove the old rules','rm -rf internal/oldtax',''),('Update the branch','git push --force-with-lease origin feat/tax-rules','done')],subs=[('Find every place that rounds money','Explore',6,11,12000,True)])
D=claude('Choose a chart library for reports','mobile-app',now-26*60,18,24000,model='claude-sonnet-5-6',ask=True)
E=claude('Try the redesign with one page instead','storefront',now-80*60,24,38000,fork=A)
FAST=('Faster checkout','chan_01sample','cmsg_01speed');SAFE=FAST[:2]+('cmsg_01safety',)
claude('Measure every step of the checkout','storefront',now-300*60,21,33000,app=FAST,files=['storefront/apps/web/src/checkout/Payment.tsx','storefront/packages/cart/src/total.ts'],subs=[('Time each request','Explore',2,9,8000,True)])
claude('Send tax totals with the cart','billing-api',now-270*60,18,27000,app=FAST,files=['billing-api/tax/rules.go','storefront/packages/cart/src/total.ts'])
claude('Check the rounding of every total','billing-api',now-240*60,14,16000,app=SAFE)
claude('Send receipts from the queue','billing-api',now-130*60,16,21000,err=True)
codex('Add offline mode to the mobile app','mobile-app',now-190*60,34,52000,41)
# What the Claude app remembers of the projects opened in it, as a LevelDB log.
ms=lambda ago:int((now-ago)*1000)
hist=[{'key':'epitaxy-project:chan_01sample','title':'Faster checkout','at':ms(4e3)},{'key':'epitaxy-thread:chan_01sample/cmsg_01speed','title':'Find the slowest step','parent':'Faster checkout','at':ms(5e3)},{'key':'epitaxy-thread:chan_01sample/cmsg_01safety','title':'Keep every total correct','parent':'Faster checkout','at':ms(6e3)},
{'key':'epitaxy-project:chan_02sample','title':'Weekly product update','at':ms(9e3)},{'key':'epitaxy-thread:chan_02sample/cmsg_02notes','title':'Collect what shipped this week','parent':'Weekly product update','at':ms(9.5e3)},{'key':'epitaxy-thread:chan_02sample/cmsg_02mail','title':'Draft the customer email','parent':'Weekly product update','at':ms(9.9e3)}]
def sized(b):
    n=len(b);o=b''
    while n>127:o+=bytes([n&127|128]);n>>=7
    return o+bytes([n])+b
batch=(1).to_bytes(8,'little')+(1).to_bytes(4,'little')+b'\x01'+sized(b'_https://claude.ai\0\x01cmdk-navigation-history:a:b')+sized(b'\x01'+json.dumps(hist).encode())
ls=H+'/Library/Application Support/Claude/Local Storage/leveldb';os.makedirs(ls)
open(ls+'/000001.log','wb').write(b'crc_'+len(batch).to_bytes(2,'little')+b'\x01'+batch)
os.makedirs(H+'/.codex',exist_ok=True);open(H+'/.codex/config.toml','w').write(''.join(f'[projects."{code}{p}"]\ntrust_level = "trusted"\n' for p in ('storefront','mobile-app')))
os.makedirs(H+'/.claude/sessions',exist_ok=True)
pids=[]
for s,st in((B,'busy'),(C,'busy'),(D,'waiting')):
    p=subprocess.Popen(['python3','-c','import time,os\nb=bytearray(os.urandom(1<<20))*%d\ne=time.time()+900\nwhile time.time()<e:\n  sum(range(%d));time.sleep(.05)'%({'busy':190,'waiting':95}[st],{'busy':250000,'waiting':900}[st])],start_new_session=True,stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL);pids.append(p.pid)
    json.dump({'pid':p.pid,'sessionId':s,'status':st,'waitingFor':'a choice' if st=='waiting' else ''},open(f'{H}/.claude/sessions/{p.pid}.json','w'))
print('stand-ins:',*pids)
json.dump({'cachedUsageUtilization':{'fetchedAtMs':int((now-240)*1000),'utilization':{'five_hour':{'utilization':46,'resets_at':iso(now+2.4*3600)},'seven_day':{'utilization':63,'resets_at':iso(now+2.1*86400)}}}},open(H+'/.claude.json','w'))
