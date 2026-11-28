use crate::api::KickClient;
use serde_json::{Value,json};
use std::time::{SystemTime,UNIX_EPOCH};
fn now()->u64{SystemTime::now().duration_since(UNIX_EPOCH).unwrap_or_default().as_millis() as u64}
fn classify(title:&str,description:&str)->Option<(&'static str,u64)>{
 let mut base=title;let mut hours=1;
 for h in [3,5,10]{let suffix=format!(" ({h}h)");if let Some(value)=title.strip_suffix(&suffix){base=value;hours=h;break}}
 let (kind,effect)=match base{"Bônus +15% XP PokeIdle"=>("xp","xp"),"Bônus de +15% Capture Boost"=>("capture","captura"),"Bônus de +15% Secret Lure"=>("shiny","shiny"),_=>return None};
 let desc=description.to_lowercase();if !desc.contains("pokeidle")||!desc.contains(effect){return None};Some((kind,hours*60))
}
pub async fn read(client:&KickClient,channel:&str,user_id:u64)->anyhow::Result<Value>{
 if channel.is_empty()||channel.len()>64||!channel.bytes().all(|c|c.is_ascii_lowercase()||c.is_ascii_digit()||c==b'_'||c==b'-'){anyhow::bail!("Invalid channel")}
 let owner=client.me().await?;if owner.id!=user_id{anyhow::bail!("Identity mismatch")}
 let info=client.channel_info(channel).await?;
 let points=client.points(channel).await?;if points<0{anyhow::bail!("Invalid balance")}
 let catalogue=client.reward_catalogue(channel).await?;let rows=catalogue.get("data").and_then(Value::as_array).ok_or_else(||anyhow::anyhow!("Catalogue unavailable"))?;
 let mut rewards=Vec::new();for row in rows.iter().take(256){
  let title=row["title"].as_str().unwrap_or("");let description=row["description"].as_str().unwrap_or("");let Some((kind,minutes))=classify(title,description)else{continue};let id=row["id"].as_str().unwrap_or("");let cost=row["cost"].as_i64().unwrap_or(0);
  if id.len()!=26||!id.bytes().all(|c|c.is_ascii_alphanumeric())||cost<=0||cost>1_000_000_000{continue}
  let available=row["is_enabled"]==true&&row["is_paused"]==false&&row["is_user_input_required"]==false&&row["prompt"].as_str().unwrap_or("").is_empty();
  rewards.push(json!({"id":id,"type":kind,"title":title,"description":description,"cost":cost,"minutes":minutes,"available":available,"reason":if available{""}else{"Reward disabled, paused, requires input, or availability unknown"}}));
 }
 Ok(json!({"channel":channel,"channel_id":info.id.to_string(),"user_id":user_id.to_string(),"balance":points,"verified_at":now(),"rewards":rewards}))
}
pub fn select(quote:&Value,request:&Value)->Option<Value>{
 let reward=&request["reward"];quote["rewards"].as_array()?.iter().find(|row|row["id"]==reward["id"]&&row["type"]==reward["type"]&&row["cost"]==reward["cost"]&&row["available"]==true&&quote["balance"].as_i64().is_some_and(|balance|balance>=row["cost"].as_i64().unwrap_or(i64::MAX))).cloned()
}
#[cfg(test)]mod tests{use super::*;#[test]fn only_verified_boosts(){assert_eq!(classify("Bônus +15% XP PokeIdle","1 hora de XP no PokeIdle"),Some(("xp",60)));assert_eq!(classify("Bônus de +15% Secret Lure (3h)","3 horas na chance de shiny no PokeIdle"),Some(("shiny",180)));assert!(classify("XP donation","PokeIdle").is_none());assert!(classify("Bônus de +15% Capture Boost","Something unrelated").is_none());}}
