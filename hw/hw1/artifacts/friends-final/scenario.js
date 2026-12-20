import http from 'k6/http';
import {check} from 'k6';
import {Rate} from 'k6/metrics';
import {BASE_URL, EVENT_ID, SECTORS_PER_EVENT, sectorID, uuid, createOrder, pay, tickets} from './lib.js';
const serverErrors=new Rate('server_errors');
const groupSuccess=new Rate('group_success');
export const options={
 scenarios:{friends:{executor:'constant-arrival-rate',rate:Number(__ENV.RATE||20),timeUnit:'1s',duration:__ENV.DURATION||'90s',preAllocatedVUs:200,maxVUs:200}},
 summaryTrendStats:['avg','p(50)','p(95)','p(99)','max'],
 thresholds:{server_errors:['rate<0.01'],checks:['rate==1'],group_success:['rate>0.1'],dropped_iterations:['count==0'],
 'http_req_duration{name:group}':['p(99)<500'],'http_req_duration{name:group,expected_response:true}':['p(99)<500'],
 'http_req_duration{name:queue_join}':['p(99)<500'],'http_req_duration{name:group_replay}':['p(99)<500'],
 'http_req_duration{name:order}':['p(99)<500'],'http_req_duration{name:pay}':['p(99)<800'],'http_req_duration{name:tickets}':['p(99)<500']}
};
function observe(r){serverErrors.add(r.status===0||r.status>=500);return r;}
export default function(){
  const user=uuid();
 const admission=observe(http.post(`${BASE_URL}/v1/events/${EVENT_ID}/queue/join`,JSON.stringify({user_id:user}),{headers:{'Content-Type':'application/json'},tags:{name:'queue_join'}}));
 check(admission,{'допуск получен':r=>r.status===200});
 const token=admission.status===200?admission.json('token'):null;if(!token)return;
 const count=Number(__ENV.GROUP_COUNT||2);
 const sector=__ENV.HOT==='1'?sectorID(1):sectorID(1+Math.floor(Math.random()*(SECTORS_PER_EVENT-2)));
 const key=uuid(),body=JSON.stringify({event_id:EVENT_ID,sector_id:sector,user_id:user,count});
 const params={headers:{'Content-Type':'application/json','X-Admission-Token':token,'Idempotency-Key':key},tags:{name:'group'},responseCallback:http.expectedStatuses(201)};
 const r=observe(http.post(`${BASE_URL}/v1/holds/group`,body,params));groupSuccess.add(r.status===201);
 check(r,{'группа создана либо атомарный конфликт':r=>r.status===201||r.status===409});if(r.status!==201)return;
 const group=r.json();check(group,{'число hold совпало':g=>g.holds.length===count});
 const replay=observe(http.post(`${BASE_URL}/v1/holds/group`,body,{...params,tags:{name:'group_replay'}}));
 check(replay,{'повтор вернул ту же группу':r=>r.status===201&&r.json('id')===group.id});
 const order=observe(createOrder(user,group.holds.map(h=>h.id)));check(order,{'заказ создан':r=>r.status===201});if(order.status!==201)return;
 const paid=observe(pay(order.json('id'),uuid()));check(paid,{'заказ оплачен':r=>r.status===200&&r.json('status')==='paid'});if(paid.status!==200)return;
 const result=observe(tickets(user));check(result,{'выпущены все билеты':r=>r.status===200&&(r.json('tickets')||[]).length===count});
}



