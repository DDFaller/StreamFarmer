#[allow(dead_code)]
mod api;
#[allow(dead_code)]
mod watcher;
mod rewards;

use api::KickClient;
use serde::{Deserialize, Serialize};
use serde_json::{Value, json};
use std::{collections::{HashMap, HashSet}, io::{BufRead, Write}, sync::{Arc, atomic::Ordering}, time::{Duration, SystemTime, UNIX_EPOCH}};
use tokio::time::Instant;
use tokio_util::sync::CancellationToken;
use watcher::{Connection, WatchStats, WatchTarget};

fn now() -> u64 { SystemTime::now().duration_since(UNIX_EPOCH).unwrap_or_default().as_millis() as u64 }
fn emit(value: Value) { println!("{value}"); let _ = std::io::stdout().flush(); }
fn default_points() -> u64 { 60 }
fn default_lookup() -> u64 { 300 }
fn default_pause() -> u64 { 1800 }
const MAX_WATCHED_CHANNELS:usize=1;

#[derive(Clone, Deserialize)]
#[serde(rename_all = "camelCase")]
struct Config {
    channels: Vec<String>,
    #[serde(default)] preferred_channel: String,
    #[serde(default = "default_points")] points_interval: u64,
    #[serde(default = "default_lookup")] lookup_interval: u64,
    #[serde(default = "default_pause")] no_gain_seconds: u64,
}
impl Config {
    fn valid(&self) -> bool {
        (self.preferred_channel.is_empty() || self.channels.contains(&self.preferred_channel)) && (1..=8).contains(&self.channels.len()) && self.channels.iter().all(|s| !s.is_empty() && s.len() <= 64 && s.bytes().all(|c| c.is_ascii_lowercase() || c.is_ascii_digit() || c == b'_' || c == b'-'))
            && (60..=3600).contains(&self.points_interval) && (300..=86400).contains(&self.lookup_interval) && self.no_gain_seconds == 1800
    }
}
#[derive(Default, Serialize)]
#[serde(rename_all = "camelCase")]
struct Channel {
    channel: String,
    channel_id: Option<u64>,
    points: Option<i64>,
    verified_at: Option<u64>,
    last_increase_at: Option<u64>,
    live: bool,
    viewers: u64,
    eligible: bool,
    #[serde(skip)] target: Option<WatchTarget>,
    #[serde(skip)] next_points: u64,
}

async fn refresh(client: &KickClient, cfg: &Config, channels: &mut HashMap<String, Channel>, active: &[WatchTarget], live_due: bool) -> anyhow::Result<()> {
    for slug in &cfg.channels {
        let row = channels.entry(slug.clone()).or_insert_with(|| Channel {channel:slug.clone(), ..Default::default()});
        if live_due {
            match client.channel_info(slug).await {
                Ok(info) => {
                    row.channel_id = Some(info.id);
                    row.target = info.livestream.filter(|l| l.is_live && !info.is_banned).and_then(|l| {
                        row.viewers = l.viewer_count;
                        Some(WatchTarget {slug:slug.clone(), channel_id:info.id, livestream_id:l.id, vod_id:l.vod_id?})
                    });
                    row.live = row.target.is_some();
                    match client.points_settings(slug).await {
                        Ok(settings) => row.eligible = settings.channel_points_enabled,
                        Err(e) if api::is_unauthorized(&e) => return Err(e),
                        Err(_) => row.eligible = false,
                    }
                }
                Err(e) if api::is_unauthorized(&e) => return Err(e),
                Err(_) => { row.live = false; row.target = None; }
            }
        }
        if now() >= row.next_points {
            row.next_points = now() + 1000 * if active.iter().any(|target|target.slug==*slug) {cfg.points_interval} else {cfg.lookup_interval};
            match client.points(slug).await {
                Ok(points) if points >= 0 => {
                    let at = now();
                    if row.points.is_some_and(|old| points > old) { row.last_increase_at = Some(at); }
                    row.points = Some(points); row.verified_at = Some(at);
                    emit(json!({"type":"balance","channel":slug,"channelId":row.channel_id,"points":points,"verifiedAt":at,"lastIncreaseAt":row.last_increase_at,"source":"kick-api"}));
                }
                Err(e) if api::is_unauthorized(&e) => return Err(e),
                _ => emit(json!({"type":"warning","message":"Balance read unavailable; previous observation retained"})),
            }
        }
        tokio::time::sleep(Duration::from_millis(350)).await;
    }
    Ok(())
}

// Hold suitable channels for 15 minutes, then apply the existing points/viewer ranking.
fn allocate(channels:&HashMap<String,Channel>,held:&HashSet<String>,paused:&HashSet<String>,preferred:&str)->Vec<WatchTarget>{
    let mut rows:Vec<_>=channels.values().filter(|row|row.live&&row.eligible&&row.target.is_some()&&!paused.contains(&row.channel)).collect();
    rows.sort_by(|a,b|(b.channel==preferred).cmp(&(a.channel==preferred)).then(held.contains(&b.channel).cmp(&held.contains(&a.channel))).then((b.points.unwrap_or(0)>0).cmp(&(a.points.unwrap_or(0)>0))).then(b.viewers.cmp(&a.viewers)).then(a.channel.cmp(&b.channel)));
    rows.into_iter().take(MAX_WATCHED_CHANNELS).filter_map(|row|row.target.clone()).collect()
}
fn pause_stalled(channels:&HashMap<String,Channel>,active:&[WatchTarget],since:&mut HashMap<String,u64>,paused:&mut HashSet<String>,at:u64,no_gain_seconds:u64){
    for target in active{
        if let Some(row)=channels.get(&target.slug){
            let last=since.entry(target.slug.clone()).or_insert(at);
            *last=(*last).max(row.last_increase_at.unwrap_or(0));
            if row.live&&at.saturating_sub(*last)>=no_gain_seconds*1000{paused.insert(target.slug.clone());}
        }
    }
}

async fn run(mut cfg: Config, client: KickClient, mut input: tokio::sync::mpsc::Receiver<Value>, cancel: CancellationToken) -> anyhow::Result<()> {
    let stats = Arc::new(WatchStats::default());
    let interval = client.watch_event_interval().await.unwrap_or(120).max(30);
    let conn = Connection::spawn(client.clone(), Duration::from_secs(interval), true, stats.clone(), "desk".into());
    let mut channels: HashMap<String, Channel> = HashMap::new();
    let mut active:Vec<WatchTarget>=Vec::new();
    let mut selected_at:HashMap<String,Instant>=HashMap::new();
    let mut no_gain_since:HashMap<String,u64>=HashMap::new();
    let mut next_live = Instant::now();
    let mut next_identity = Instant::now() + Duration::from_secs(300);
    let owner = client.me().await?;
    let mut last_lookup = Instant::now() - Duration::from_secs(60);
    let mut paused:HashSet<String>=HashSet::new();
    let mut tick = tokio::time::interval(Duration::from_secs(5));
    tick.set_missed_tick_behavior(tokio::time::MissedTickBehavior::Delay);
    let result = loop {
        tokio::select! {
            _ = cancel.cancelled() => break Ok(()),
            message = input.recv() => {
                let Some(message) = message else { break Ok(()); };
                match message["action"].as_str() {
                    Some("configure") => match serde_json::from_value::<Config>(message) {
                        Ok(next) if next.valid() => {
                            cfg = next; channels.retain(|s,_| cfg.channels.contains(s)); next_live = Instant::now();
                            paused.clear();for value in no_gain_since.values_mut(){*value=now();}
                        }
                        _ => emit(json!({"type":"warning","message":"Invalid farmer configuration"})),
                    },
                    Some("lookup") if last_lookup.elapsed() >= Duration::from_secs(60) => {
                        last_lookup = Instant::now(); for row in channels.values_mut() { row.next_points = 0; }
                    }
                    _ => {}
                }
            }
            _ = tick.tick() => {
                let update = async {
                    if Instant::now() >= next_identity {
                        let current = client.me().await?;
                        if current.id != owner.id { return Err(api::ApiError::Unauthorized.into()); }
                        next_identity = Instant::now() + Duration::from_secs(300);
                    }
                    let live_due = Instant::now() >= next_live;
                    if live_due { next_live = Instant::now() + Duration::from_secs(120); }
                    refresh(&client, &cfg, &mut channels, &active, live_due).await
                };
                let outcome = tokio::select! { _ = cancel.cancelled() => break Ok(()), r = update => r };
                if let Err(error) = outcome {
                    if api::is_unauthorized(&error) { break Err(error); }
                    emit(json!({"type":"warning","message":"Platform request unavailable; retrying with bounded backoff"}));
                    tokio::select! { _ = cancel.cancelled() => break Ok(()), _ = tokio::time::sleep(Duration::from_secs(30 + fastrand::u64(0..15))) => {} }
                }
                if stats.unauthorized.load(Ordering::Relaxed) { break Err(api::ApiError::Unauthorized.into()); }
                pause_stalled(&channels,&active,&mut no_gain_since,&mut paused,now(),cfg.no_gain_seconds);
                let held=active.iter().filter(|target|selected_at.get(&target.slug).is_some_and(|at|at.elapsed()<Duration::from_secs(900))).map(|target|target.slug.clone()).collect();
                let selected=allocate(&channels,&held,&paused,&cfg.preferred_channel);
                for old in &active{if !selected.contains(old){conn.remove(old.channel_id);selected_at.remove(&old.slug);no_gain_since.remove(&old.slug);}}
                for next in &selected{if !active.contains(next){conn.add(next.clone());no_gain_since.insert(next.slug.clone(),now());selected_at.insert(next.slug.clone(),Instant::now());if let Some(row)=channels.get_mut(&next.slug){row.next_points=0;}}}
                active=selected;
                let observations:Vec<_>=active.iter().map(|target|json!({"channel":target.slug,"tracking":stats.tracking_for(target.channel_id),"watchEvents":stats.events_for(target.channel_id)})).collect();
                let mut paused_channels:Vec<_>=paused.iter().cloned().collect();paused_channels.sort();
                emit(json!({"type":"state","status":if !active.is_empty(){"running"}else if !paused.is_empty(){"paused"}else{"waiting"},"channel":active.first().map(|s|&s.slug),"tracking":active.first().is_some_and(|s|stats.tracking_for(s.channel_id)),"watchEvents":active.first().map(|s|stats.events_for(s.channel_id)).unwrap_or(0),"activeChannels":observations,"pausedChannels":paused_channels,"channels":channels.values().collect::<Vec<_>>(),"observedAt":now()}));
            }
        }
    };
    conn.shutdown().await;
    result
}

#[tokio::main(flavor="current_thread")]
async fn main() {
    let _ = rustls::crypto::ring::default_provider().install_default();
    let cancel = CancellationToken::new();
    let reader_cancel = cancel.clone();
    let (tx, mut rx) = tokio::sync::mpsc::channel(8);
    std::thread::spawn(move || {
        let stdin = std::io::stdin(); let mut reader = stdin.lock();
        loop {
            let mut bytes = Vec::new();
            let mut limited = std::io::Read::take(&mut reader, 65537);
            if limited.read_until(b'\n', &mut bytes).unwrap_or(0) == 0 || bytes.len() > 65536 { break; }
            match serde_json::from_slice::<Value>(&bytes) {
                Ok(v) if v["action"] == "stop" => break,
                Ok(v) => if tx.blocking_send(v).is_err() { break; },
                Err(_) => break,
            }
        }
        reader_cancel.cancel();
    });
    let work = async {
        let first = tokio::time::timeout(Duration::from_secs(15), rx.recv()).await?.ok_or_else(||anyhow::anyhow!("Missing input"))?;
        let token = first["token"].as_str().filter(|s| !s.is_empty() && s.len() <= 8192).ok_or_else(||anyhow::anyhow!("Missing session"))?;
        let inspect = first["action"] == "inspect";
        let login = first["login"].as_str().filter(|s| !s.is_empty());
        if !inspect && login.is_none() { anyhow::bail!("Missing login"); }
        let client = KickClient::new(token.to_owned())?;
        let user = client.me().await?;
        if login.is_some_and(|login| !user.username.eq_ignore_ascii_case(login)) || first["userId"].as_u64().is_some_and(|id|id != user.id) { anyhow::bail!("Identity mismatch"); }
        emit(json!({"type":"identity","userId":user.id,"login":user.username,"verifiedAt":now()}));
        if first["action"]=="reward-read"||first["action"]=="reward-redeem"{
            let channel=first["channel"].as_str().ok_or_else(||anyhow::anyhow!("Missing channel"))?;
            let mut quote=rewards::read(&client,channel,user.id).await?;
            if first["action"]=="reward-read"{emit(json!({"type":"reward-quote","quote":quote}));return Ok(())}
            let transaction=first["transactionId"].as_str().filter(|id|id.len()==26&&id.bytes().all(|c|c.is_ascii_alphanumeric())).ok_or_else(||anyhow::anyhow!("Invalid transaction"))?;
            if quote["channel_id"]!=first["channelId"]||rewards::select(&quote,&first).is_none(){emit(json!({"type":"reward-result","state":"rejected","message":"Reward, price or availability changed"}));return Ok(())}
            quote["reward"]=rewards::select(&quote,&first).unwrap_or(Value::Null);
            emit(json!({"type":"reward-ready","quote":quote}));
            let authorization=tokio::time::timeout(Duration::from_secs(10),rx.recv()).await?.ok_or_else(||anyhow::anyhow!("Authorization missing"))?;
            if authorization["action"]!="authorize"||authorization["transactionId"]!=transaction{anyhow::bail!("Authorization mismatch")}
            let fresh=rewards::read(&client,channel,user.id).await?;
            let Some(reward)=rewards::select(&fresh,&first).filter(|reward|fresh["channel_id"]==first["channelId"]&&first["reserve"].as_i64().is_some_and(|reserve|reserve>=0&&fresh["balance"].as_i64().unwrap_or(-1)-reward["cost"].as_i64().unwrap_or(i64::MAX)>=reserve))else{emit(json!({"type":"reward-result","state":"rejected","message":"Reward, balance or price changed"}));return Ok(())};
            let result=client.redeem_reward_once(channel,reward["id"].as_str().unwrap_or(""),transaction).await;
            match result{
                Ok((status,body)) if (200..300).contains(&status)&&body.get("data").is_some_and(|data|!data.is_null())&&body.get("error").is_none_or(Value::is_null) =>emit(json!({"type":"reward-result","state":"accepted","message":"Platform accepted redemption; game credit not verified"})),
                Ok((status,_)) if [400,401,403,404,422].contains(&status)=>emit(json!({"type":"reward-result","state":"rejected","message":"Platform rejected redemption"})),
                _=>emit(json!({"type":"reward-result","state":"uncertain","message":"Delivery uncertain; do not retry automatically"})),
            };return Ok(())
        }
        if inspect || first["action"] == "verify" { return Ok(()); }
        if first["action"] != "start" { anyhow::bail!("Invalid command"); }
        let cfg: Config = serde_json::from_value(first)?;
        if !cfg.valid() { anyhow::bail!("Invalid configuration"); }
        run(cfg, client, rx, cancel.clone()).await
    };
    let result = tokio::select! { _ = cancel.cancelled() => Ok(()), result = work => result };
    match result {
        Ok(()) => emit(json!({"type":"stopped"})),
        Err(error) => {
            let kind = if api::is_unauthorized(&error) {"unauthorized"} else if let Some(http) = error.downcast_ref::<reqwest::Error>() {if http.is_builder() {"client-config"} else if http.is_connect() {"connection"} else {"http"}} else if error.downcast_ref::<api::ApiError>().is_some() {"platform-response"} else {"identity-or-input"};
            emit(json!({"type":"error","kind":kind,"message":"Session rejected, identity mismatch, or platform unavailable; verify this account"})); std::process::exit(1);
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    fn row(slug:&str,id:u64,points:i64,viewers:u64)->Channel{Channel{channel:slug.into(),live:true,eligible:true,viewers,points:Some(points),target:Some(WatchTarget{slug:slug.into(),channel_id:id,livestream_id:id,vod_id:"fixture".into()}),..Default::default()}}
    #[test]
    fn allocation_is_one_and_preserves_ranking(){
        let mut rows=HashMap::new();
        for entry in [row("points",1,10,1),row("popular",2,0,10000),row("other",3,0,100),row("fourth",4,0,1)]{rows.insert(entry.channel.clone(),entry);}
        let selected=allocate(&rows,&HashSet::new(),&HashSet::new(),"");assert_eq!(selected.iter().map(|s|s.slug.as_str()).collect::<Vec<_>>(),["points"]);
        let held=HashSet::from(["fourth".into()]);let selected=allocate(&rows,&held,&HashSet::new(),"");assert_eq!(selected[0].slug,"fourth");assert_eq!(selected.len(),1);
        rows.get_mut("points").unwrap().eligible=false;rows.get_mut("popular").unwrap().live=false;
        assert_eq!(allocate(&rows,&HashSet::new(),&HashSet::new(),"").len(),1);
        let cfg:Config=serde_json::from_value(json!({"channels":["axt"]})).unwrap();assert!(cfg.valid());assert!(!(Config{channels:vec!["../token".into()],..cfg}).valid());
    }
    #[test]
    fn preferred_stream_preempts_held_and_falls_back() {
        let mut rows=HashMap::from([("axt".into(),row("axt",1,0,1)),("other".into(),row("other",2,10,100))]);
        let held=HashSet::from(["other".into()]);
        assert_eq!(allocate(&rows,&held,&HashSet::new(),"axt")[0].slug,"axt");
        rows.get_mut("axt").unwrap().live=false;
        assert_eq!(allocate(&rows,&held,&HashSet::new(),"axt")[0].slug,"other");
        rows.get_mut("axt").unwrap().live=true;
        rows.get_mut("axt").unwrap().eligible=false;
        assert_eq!(allocate(&rows,&held,&HashSet::new(),"axt")[0].slug,"other");
        rows.get_mut("axt").unwrap().eligible=true;
        assert_eq!(allocate(&rows,&held,&HashSet::from(["axt".into()]),"axt")[0].slug,"other");
    }
    #[test]
    fn pause_is_per_channel_and_fills_freed_slots(){
        let rows=HashMap::from([("one".into(),row("one",1,10,100)),("two".into(),row("two",2,10,90)),("three".into(),row("three",3,10,80)),("spare".into(),row("spare",4,0,1))]);
        let active=allocate(&rows,&HashSet::new(),&HashSet::new(),"");let mut since=HashMap::from([("one".into(),1),("two".into(),1_000_000),("three".into(),1_000_000)]);let mut paused=HashSet::new();
        pause_stalled(&rows,&active,&mut since,&mut paused,1_800_001,1800);assert_eq!(paused,HashSet::from(["one".into()]));
        let selected=allocate(&rows,&HashSet::new(),&paused,"");assert_eq!(selected.len(),1);assert_eq!(selected[0].slug,"two");assert!(!selected.iter().any(|s|s.slug=="one"));
        pause_stalled(&rows,&active,&mut since,&mut paused,1_800_002,1800);assert!(paused.contains("one"));
    }
}
