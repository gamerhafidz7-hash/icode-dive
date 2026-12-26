import test from 'node:test';
import assert from 'node:assert/strict';
import {activity,addActivity} from '../src/shared/activity';

test('partial and missing final flags do not create transcript rows',()=>{
 for(const final of [false,undefined]) assert.equal(activity({type:'input_transcript',delta:'Buka',final},1),null);
 const row=activity({type:'input_transcript',text:'Buka Chrome',final:true},2)!;
 assert.equal(row.status,'Kamu');
 assert.equal(addActivity([row],{...row,id:'repeat'}).length,1);
 assert.equal(addActivity([row],{...row,id:'next',createdAt:row.createdAt+3000}).length,2);
});
test('update action in place and keep uncertain results distinct',()=>{
 const call={callId:'c1',name:'open_app',arguments:{name:'Chrome'}};
 const row=activity({...call,type:'tool_call'},1)!;
 const result=activity({callId:'c1',type:'tool_result',ok:true,status:'unverified'},2)!;
 const rows=addActivity([row],result);
 assert.equal(rows.length,1);
 assert.equal(rows[0].title,'Buka Chrome');
 assert.equal(rows[0].status,'Periksa');
});
